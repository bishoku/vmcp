package audit

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPendingLifecycleAndCadence(t *testing.T) {
	p := batchDatabase(t)
	seedRetention(t, p, interleaved)
	seedRetention(t, p, `WITH ids AS (SELECT gen_random_uuid() a,gen_random_uuid() b)
 INSERT INTO audit_events(virtual_server,method,status,operation_id,request_id,stage,ts)
 SELECT 'v','test','started',a,a,'admission',now()-interval '1 hour' FROM ids
 UNION ALL SELECT 'v','test','ok',b,b,'outcome',now()-interval '2 hours' FROM ids`)
	s, err := Pending(t.Context(), p)
	if err != nil || s.Incomplete != 1 || s.OldestIncompleteAgeSeconds < 3600 || s.OldestIncompleteAgeSeconds > 3700 {
		t.Fatal(s, err)
	}
	seedRetention(t, p, "VACUUM ANALYZE audit_events")
	settled, err := Pending(t.Context(), p)
	if err != nil || settled.Incomplete != s.Incomplete || settled.OldestIncompleteAgeSeconds < 3600 || settled.OldestIncompleteAgeSeconds > 3700 {
		t.Fatal(settled, err)
	}
	if pendingDelay(time.Millisecond) != 30*time.Second || pendingDelay(2*time.Second) != time.Minute || pendingDelay(5*time.Second) != 2*time.Minute {
		t.Fatal("sampling cadence outside budget")
	}
}

func TestExporterBoundedRepairAndRetention(t *testing.T) {
	ctx := t.Context()
	p := batchDatabase(t)
	e := &Exporter{Pool: p, Consumer: "repair"}
	if err := e.Register(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err := p.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(virtual_server,method,status,ts) VALUES('v','late','ok',now()-interval '90 days')`); err != nil {
		t.Fatal(err)
	}
	seedRetention(t, p, `INSERT INTO audit_events(virtual_server,method,status,ts)
 SELECT 'v','test','ok',now()-interval '90 days' FROM generate_series(1,4700)`)
	if err := e.Fill(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := Purge(ctx, p, time.Hour); err != nil || n != 0 {
		t.Fatal("unacknowledged events removed", n, err)
	}
	for i := 0; i < 28; i++ {
		// Only the original worker may repair the late ID. Keep the head
		// moving so a sweep without a fixed horizon could miss it.
		seedRetention(t, p, `INSERT INTO audit_events(virtual_server,method,status) VALUES('v','new','ok')`)
		if err := e.Fill(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var missing int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM audit_events a WHERE NOT EXISTS(SELECT FROM audit_deliveries d WHERE d.consumer='repair' AND d.event_id=a.event_id)`).Scan(&missing); err != nil || missing != 0 {
		t.Fatal("missed receipts", missing, err)
	}
	// A restarted worker must recognize all existing receipts.
	e = &Exporter{Pool: p, Consumer: e.Consumer}
	before := p.Stat().AcquireCount()
	if added, err := e.fill(ctx); added || err != nil || p.Stat().AcquireCount() != before+1 {
		t.Fatal("fill must use one statement", err)
	}
}

func TestIdleRetentionBudget(t *testing.T) {
	p := batchDatabase(t)
	// An idle probe must finish even while a hold writer excludes cleanup.
	tx, err := p.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "LOCK TABLE audit_legal_holds IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	before := p.Stat().AcquireCount()
	for _, payload := range []bool{true, false} {
		if n, more, err := sweep(t.Context(), p, time.Hour, payload, &position{}); err != nil || more || n != 0 {
			t.Fatal(n, more, err)
		}
	}
	if p.Stat().AcquireCount() != before+2 {
		t.Fatal("idle sweep opened extra connections")
	}
}

// Opt in on disposable PostgreSQL. Compare plans on the same relation and
// retain buffer/WAL counts in verbose test output, without timing assertions.
func TestBackgroundSQLPlans(t *testing.T) {
	// Required integration runs exercise EXPLAIN even without pg_stat_statements.
	if os.Getenv("VMCP_TEST_BACKGROUND_PLANS") != "1" && os.Getenv("VMCP_REQUIRE_INTEGRATION") != "1" {
		t.Skip("opt-in journal measurement")
	}
	p := batchDatabase(t)
	seedRetention(t, p, strings.Replace(interleaved, "1,500", "1,100000", 1))
	explain := func(name, sql string, args ...any) {
		t.Helper()
		rows, err := p.Query(t.Context(), "EXPLAIN (ANALYZE,BUFFERS,WAL,TIMING OFF) "+sql, args...)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			t.Log(name, line)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	const previous = `SELECT count(*),min(a.ts) FROM audit_events a WHERE a.stage='admission' AND NOT EXISTS(SELECT 1 FROM audit_events o WHERE o.operation_id=a.operation_id AND o.stage='outcome')`
	seedRetention(t, p, "ANALYZE audit_events")
	explain("fresh-original", previous)
	explain("fresh-current", pendingSQL)
	seedRetention(t, p, "VACUUM ANALYZE audit_events")
	explain("settled-original", previous)
	explain("settled-current", pendingSQL)
	seedRetention(t, p, `INSERT INTO audit_export_state(consumer) VALUES('measure');
 INSERT INTO audit_deliveries(consumer,event_id,state) SELECT 'measure',event_id,'delivered' FROM audit_events`)
	seedRetention(t, p, "VACUUM ANALYZE audit_deliveries")
	explain("idle-original", `INSERT INTO audit_deliveries(consumer,event_id)
 SELECT $1,a.event_id FROM audit_events a WHERE a.tenant_id=(SELECT vmcp_tenant_id()) AND EXISTS(SELECT 1 FROM audit_export_state WHERE consumer=$1 AND active)
 AND NOT EXISTS(SELECT 1 FROM audit_deliveries d WHERE d.consumer=$1 AND d.event_id=a.event_id)
 ORDER BY a.id LIMIT 500 ON CONFLICT DO NOTHING`, "measure")
	explain("idle-current", fillSQL, "measure", int64(200000), int64(100000), int64(200000))
}

// Hold both publishers inside the acknowledgement boundary. Retention must
// preserve leased and unclaimed evidence, then drain everything except the hold.
type pausedSink struct {
	started   chan struct{}
	resume    chan struct{}
	delivered atomic.Int64
}

func (s *pausedSink) Close() {}
func (s *pausedSink) Publish(ctx context.Context, _ string, _ []byte) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.resume:
		s.delivered.Add(1)
		return nil
	}
}

func TestExportersAndRetentionShareJournal(t *testing.T) {
	p := batchDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	seedRetention(t, p, `INSERT INTO audit_events(virtual_server,method,status,ts)
 SELECT 'v','test','ok',now()-interval '90 days' FROM generate_series(1,600);
 INSERT INTO audit_legal_holds(event_id,reason) SELECT event_id,'test' FROM audit_events ORDER BY id LIMIT 1`)
	measure := os.Getenv("VMCP_TEST_BACKGROUND_PLANS") == "1"
	if measure {
		seedRetention(t, p, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements")
	}
	stats := func() (calls, hits, reads, wal int64) {
		if measure {
			err := p.QueryRow(ctx, `SELECT coalesce(sum(calls),0)::bigint,coalesce(sum(shared_blks_hit),0)::bigint,
 coalesce(sum(shared_blks_read),0)::bigint,coalesce(sum(wal_bytes),0)::bigint
 FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND toplevel AND query NOT LIKE 'SELECT coalesce(sum(calls)%'`).Scan(&calls, &hits, &reads, &wal)
			if err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	calls, hits, reads, wal := stats()
	sink := &pausedSink{started: make(chan struct{}, 2), resume: make(chan struct{})}
	done := make(chan error, 2)
	start := time.Now()
	for range 2 {
		e := &Exporter{Pool: p, Consumer: "shared", Publisher: sink}
		if err := e.Register(ctx); err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				worked, err := e.Step(ctx)
				if err != nil || !worked {
					done <- err
					return
				}
			}
		}()
		// Let the first replica seed the queue before the other starts.
		select {
		case <-sink.started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if n, err := Purge(ctx, p, time.Hour); err != nil || n != 0 {
		t.Fatal("deleted before acknowledgement", n, err)
	}
	close(sink.resume)
	var deleted int64
	for workers := 2; workers > 0; {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			workers--
		case <-time.After(20 * time.Millisecond):
			n, err := Purge(ctx, p, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			deleted += n
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for {
		n, err := Purge(ctx, p, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		deleted += n
		if n == 0 {
			break
		}
	}
	if deleted != 599 || sink.delivered.Load() != 600 {
		t.Fatalf("deleted=%d delivered=%d", deleted, sink.delivered.Load())
	}
	t.Logf("two exporters, 600 receipts, one hold, elapsed=%s pool waits=%d", time.Since(start), p.Stat().EmptyAcquireCount())
	if measure {
		c, h, r, w := stats()
		t.Logf("top-level statements=%d shared hits=%d reads=%d WAL bytes=%d", c-calls, h-hits, r-reads, w-wal)
		rows, err := p.Query(ctx, `SELECT left(query,48),calls,shared_blks_hit,total_exec_time FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database()) AND toplevel ORDER BY shared_blks_hit DESC LIMIT 6`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var q string
			var n, b int64
			var ms float64
			if err := rows.Scan(&q, &n, &b, &ms); err != nil {
				t.Fatal(err)
			}
			t.Logf("%q calls=%d hits=%d ms=%.2f", q, n, b, ms)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	seedRetention(t, p, "DELETE FROM audit_legal_holds")
	if n, err := Purge(ctx, p, time.Hour); err != nil || n != 1 {
		t.Fatal("released hold", n, err)
	}
}
