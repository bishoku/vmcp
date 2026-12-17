package audit

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Advance by inspected rows, even when every row is protected. Restart at
// the oldest timestamp after a sweep so released holds and locks are retried.
type position struct {
	until *time.Time
	at    time.Time
	id    int64
	event string
}

// Resolve the small hold set by event UUID. Separate anti-joins avoid an
// OR join against the full journal for every inspected event.
const holds = `holds AS MATERIALIZED (
 SELECT h.event_id,a.operation_id,a.request_id FROM audit_legal_holds h
 CROSS JOIN LATERAL (SELECT operation_id,request_id FROM audit_events WHERE event_id=h.event_id OFFSET 0) a
)`
const unheld = `NOT EXISTS (SELECT FROM holds h WHERE h.event_id=a.event_id)
 AND NOT EXISTS (SELECT FROM holds h WHERE h.operation_id=a.operation_id)
 AND NOT EXISTS (SELECT FROM holds h WHERE h.request_id=a.request_id)`

// The chronological limit applies to seeds, never to half an operation.
// Split lifecycle and other facts to use both existing partial indexes.
// Cap locked rows at 1,000 and resume after the last inspected root.
// Freeze the sweep horizon so continuous arrivals cannot starve retries.
// Keep oversized groups for review. Count all members before SKIP LOCKED:
// missing even one lock must prevent deletion of the whole group.
const purgeEvents = `WITH ` + holds + `, seeds AS MATERIALIZED (
 SELECT ts,id,operation_id FROM audit_events
 WHERE ts < coalesce($4,now())-make_interval(secs=>$3) AND (ts,id)>($1,$2)
 ORDER BY ts,id LIMIT 500
), roots AS (
 SELECT DISTINCT ON (operation_id,CASE WHEN operation_id IS NULL THEN id END)
   operation_id,ts,id AS root FROM seeds
 ORDER BY operation_id,CASE WHEN operation_id IS NULL THEN id END,ts,id
), members AS MATERIALIZED (
 SELECT root,root AS id FROM roots WHERE operation_id IS NULL
 UNION ALL
 SELECT r.root,s.id FROM roots r CROSS JOIN LATERAL (
   SELECT id FROM audit_events WHERE operation_id=r.operation_id AND stage IN ('admission','outcome')
   UNION ALL
   SELECT id FROM audit_events WHERE operation_id=r.operation_id AND stage NOT IN ('admission','outcome')
   LIMIT 501
 ) s WHERE r.operation_id IS NOT NULL
), sizes AS MATERIALIZED (
 SELECT root,ts,n,sum(n) OVER (ORDER BY ts,root) AS running
 FROM roots JOIN (SELECT root,count(*) AS n FROM members GROUP BY root) counts USING(root)
), boundary AS (
 SELECT ts,root FROM sizes WHERE running>1000 ORDER BY ts,root LIMIT 1
), last_seed AS (
 SELECT ts,id FROM seeds
 WHERE NOT EXISTS (SELECT FROM boundary WHERE (seeds.ts,seeds.id)>=(boundary.ts,boundary.root))
 ORDER BY ts DESC,id DESC LIMIT 1
), locked AS MATERIALIZED (
 SELECT m.root,a.id,a.stage FROM members m JOIN sizes z USING(root)
 CROSS JOIN LATERAL (
 SELECT a.id,a.stage FROM audit_events a WHERE a.id=m.id
 AND a.ts < coalesce($4,now())-make_interval(secs=>$3)
 AND NOT EXISTS(SELECT FROM audit_payloads p WHERE p.event_id=a.event_id)
 AND ` + unheld + `
 AND NOT EXISTS(SELECT FROM audit_export_state s WHERE s.active AND NOT EXISTS(
   SELECT FROM audit_deliveries d WHERE d.consumer=s.consumer AND d.event_id=a.event_id
   AND (d.state='delivered' OR (d.state='dead' AND a.ts<now()-make_interval(secs=>$3 * 2)))))
 FOR UPDATE OF a SKIP LOCKED
 ) a WHERE z.n<=500 AND z.running<=1000
), complete AS (
 SELECT root,count(*) AS n FROM locked GROUP BY root
 HAVING NOT bool_or(stage='admission') OR bool_or(stage='outcome')
), eligible AS (
 SELECT root FROM complete JOIN sizes USING(root,n)
), deleted AS (
 DELETE FROM audit_events WHERE id=ANY(ARRAY(
   SELECT l.id FROM locked l JOIN eligible e USING(root)
 )) RETURNING 1
)
SELECT (SELECT count(*) FROM deleted),coalesce($4,now()),
 (SELECT count(*)=500 FROM seeds) OR EXISTS(SELECT FROM boundary),
 (SELECT ts FROM last_seed), (SELECT id FROM last_seed)`

const purgePayloads = `WITH ` + holds + `, seeds AS MATERIALIZED (
 SELECT expires_at,event_id FROM audit_payloads
 WHERE expires_at<coalesce($3,now()) AND (expires_at,event_id)>($1,$2)
 ORDER BY expires_at,event_id LIMIT 500
), candidates AS (
 SELECT p.event_id FROM seeds JOIN audit_payloads p USING(event_id) JOIN audit_events a USING(event_id)
 WHERE ` + unheld + `
 AND NOT EXISTS(SELECT FROM audit_export_state s WHERE s.active AND s.include_payload AND NOT EXISTS(
   SELECT FROM audit_deliveries d WHERE d.consumer=s.consumer AND d.event_id=p.event_id AND (d.state='delivered' OR d.envelope IS NOT NULL)))
 FOR UPDATE OF p SKIP LOCKED
), deleted AS (
 DELETE FROM audit_payloads WHERE event_id=ANY(ARRAY(SELECT event_id FROM candidates)) RETURNING 1
)
SELECT (SELECT count(*) FROM deleted),coalesce($3,now()), (SELECT count(*)=500 FROM seeds),
 (SELECT expires_at FROM seeds ORDER BY expires_at DESC,event_id DESC LIMIT 1),
 (SELECT event_id::text FROM seeds ORDER BY expires_at DESC,event_id DESC LIMIT 1)`

func sweep(ctx context.Context, pool *pgxpool.Pool, retention time.Duration, payload bool, pos *position) (int64, bool, error) {
	if !payload && retention <= 0 {
		return 0, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// An empty sweep needs neither a transaction nor the legal-hold lock.
	// A positive probe is only a hint. All deletion predicates run again
	// under the original lock and snapshot, including concurrent holds.
	if pos.until == nil {
		var due bool
		var err error
		if payload {
			err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM audit_payloads WHERE expires_at<now())`).Scan(&due)
		} else {
			err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM audit_events WHERE ts<now()-make_interval(secs=>$1))`, retention.Seconds()).Scan(&due)
		}
		if err != nil || !due {
			return 0, false, err
		}
	}
	var n int64
	var more bool
	var until time.Time
	var at *time.Time
	var id *int64
	var event *string
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Serialize with hold changes, including holds on a different event of the
		// same request. Take the deletion snapshot AFTER the lock is granted.
		// JIT compilation dominated these small pages on large journals.
		if _, err := tx.Exec(ctx, "SET LOCAL jit=off; LOCK TABLE audit_legal_holds IN SHARE MODE"); err != nil {
			return err
		}
		if payload {
			key := pos.event
			if key == "" {
				key = "00000000-0000-0000-0000-000000000000"
			}
			return tx.QueryRow(ctx, purgePayloads, pos.at, key, pos.until).Scan(&n, &until, &more, &at, &event)
		}
		return tx.QueryRow(ctx, purgeEvents, pos.at, pos.id, retention.Seconds(), pos.until).Scan(&n, &until, &more, &at, &id)
	})
	if err != nil {
		return 0, false, err
	}
	*pos = position{}
	if !more {
		return n, false, nil
	}
	pos.until = &until
	pos.at = *at
	if payload {
		pos.event = *event
	} else {
		pos.id = *id
	}
	return n, true, nil
}

// Purge runs one metadata page. The continuous worker also visits later pages.
func Purge(ctx context.Context, pool *pgxpool.Pool, retention time.Duration) (int64, error) {
	n, _, err := sweep(ctx, pool, retention, false, &position{})
	return n, err
}

// Payload expiry remains independent even when metadata retention is disabled.
func PurgePayloads(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	n, _, err := sweep(ctx, pool, 0, true, &position{})
	return n, err
}

type retentionStats struct{ deleted, failures, lastSuccess, sweeps, cursorLag atomic.Int64 }
type Retention struct{ metadata, payload retentionStats }

func (r *Retention) AppendTo(g map[string]float64) {
	for name, s := range map[string]*retentionStats{"metadata": &r.metadata, "payload": &r.payload} {
		prefix := "audit_retention_" + name + "_"
		g[prefix+"deleted_total"] = float64(s.deleted.Load())
		g[prefix+"failures_total"] = float64(s.failures.Load())
		g[prefix+"last_success_timestamp_seconds"] = float64(s.lastSuccess.Load())
		g[prefix+"cursor_lag_seconds"] = float64(s.cursorLag.Load())
		g[prefix+"sweeps_total"] = float64(s.sweeps.Load())
	}
}

type retentionJob struct {
	payload       bool
	stats         *retentionStats
	pos           position
	next          time.Time
	backoff, idle time.Duration
	productive    bool
}

func (j *retentionJob) step(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool, retention time.Duration) time.Duration {
	n, more, err := sweep(ctx, pool, retention, j.payload, &j.pos)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		j.stats.failures.Add(1)
		j.backoff = min(time.Minute, max(time.Second, j.backoff*2))
		log.ErrorContext(ctx, "audit retention failed", "payload", j.payload, "retry", j.backoff, "err", err)
		return j.backoff
	}
	if j.backoff > 0 {
		log.InfoContext(ctx, "audit retention recovered", "payload", j.payload)
	}
	j.backoff = 0
	j.productive = j.productive || n > 0
	j.stats.deleted.Add(n)
	j.stats.lastSuccess.Store(time.Now().Unix())
	if more {
		// Distance from the fixed expiry horizon, including protected
		// records. No extra oldest-row or count query on each page.
		lag := j.pos.until.Sub(j.pos.at)
		if !j.payload {
			lag -= retention
		}
		j.stats.cursorLag.Store(max(0, int64(lag.Seconds())))
		return 50 * time.Millisecond
	}
	j.stats.cursorLag.Store(0)
	j.stats.sweeps.Add(1)
	// Catch arrivals beyond the frozen horizon promptly. Back off
	// independently when only held rows (or no rows) remain.
	if j.productive {
		j.idle = time.Second
	} else {
		j.idle = min(15*time.Minute, max(time.Minute, j.idle*2))
	}
	j.productive = false
	return j.idle
}

// Run uses one worker with independent cursors and deadlines. An empty
// payload table should not be polled once per metadata page (or vice versa).
func (r *Retention) Run(ctx context.Context, log *slog.Logger, pool *pgxpool.Pool, retention time.Duration) {
	jobs := []retentionJob{{payload: true, stats: &r.payload}}
	if retention > 0 {
		jobs = append(jobs, retentionJob{stats: &r.metadata})
	}
	for ctx.Err() == nil {
		var wake time.Time
		for i := range jobs {
			j := &jobs[i]
			if !time.Now().Before(j.next) {
				delay := j.step(ctx, log, pool, retention)
				j.next = time.Now().Add(delay)
			}
			if wake.IsZero() || j.next.Before(wake) {
				wake = j.next
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(wake)):
		}
	}
}
