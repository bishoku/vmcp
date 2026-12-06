package audit

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func seedRetention(t testing.TB, p *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := p.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

const interleaved = `WITH ids AS MATERIALIZED (SELECT gen_random_uuid() op FROM generate_series(1,500))
 INSERT INTO audit_events(virtual_server,method,status,operation_id,request_id,stage,ts,audit_mode)
 SELECT 'v','test','started',op,op,'admission',now()-interval '92 days','relax' FROM ids
 UNION ALL SELECT 'v','test','ok',op,op,'outcome',now()-interval '91 days','relax' FROM ids`

func TestRetentionInterleaved(t *testing.T) {
	p := batchDatabase(t)
	seedRetention(t, p, interleaved)
	tx, err := p.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(t.Context(), "SELECT id FROM audit_events WHERE stage='outcome' LIMIT 1 FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	if n, err := Purge(t.Context(), p, 24*time.Hour); err != nil || n != 998 {
		t.Fatalf("locked pair must survive intact: %d %v", n, err)
	}
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, err := Purge(t.Context(), p, 24*time.Hour); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestRetentionPassesProtectedPage(t *testing.T) {
	p := batchDatabase(t)
	seedRetention(t, p, `INSERT INTO audit_events(virtual_server,method,status,operation_id,request_id,stage,ts)
 SELECT 'v','test','started',gen_random_uuid(),gen_random_uuid(),'admission',now()-interval '92 days' FROM generate_series(1,500);
 INSERT INTO audit_events(virtual_server,method,status,ts) VALUES ('v','later','ok',now()-interval '91 days')`)
	var r Retention
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), p, 24*time.Hour) }()
	defer func() { cancel(); <-done }()
	end := time.Now().Add(5 * time.Second)
	for r.metadata.sweeps.Load() == 0 && time.Now().Before(end) {
		time.Sleep(10 * time.Millisecond)
	}
	g := map[string]float64{}
	r.AppendTo(g)
	if g["audit_retention_metadata_deleted_total"] != 1 || g["audit_retention_metadata_failures_total"] != 0 || g["audit_retention_metadata_last_success_timestamp_seconds"] == 0 {
		t.Fatal(g)
	}
}

func TestRetentionHoldDuringCleanup(t *testing.T) {
	p := batchDatabase(t)
	seedRetention(t, p, `WITH r AS (SELECT gen_random_uuid() id)
 INSERT INTO audit_events(virtual_server,method,status,request_id,ts)
 SELECT 'v',m,'ok',id,now()-interval '92 days' FROM r CROSS JOIN unnest(ARRAY['held','sibling']) m;
 INSERT INTO audit_payloads(event_id,ciphertext,expires_at) SELECT event_id,'x',now()-interval '1 day' FROM audit_events WHERE method='sibling'`)
	tx, err := p.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(t.Context(), `INSERT INTO audit_legal_holds(event_id,reason) SELECT event_id,'case' FROM audit_events WHERE method='held'`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := PurgePayloads(t.Context(), p); done <- err }()
	// Wait for the worker to queue behind the uncommitted hold.
	end := time.Now().Add(3 * time.Second)
	for {
		var waiting bool
		if err := p.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='audit_legal_holds'::regclass AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(end) {
			t.Fatal("cleanup did not wait for hold")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if n, err := Purge(t.Context(), p, 24*time.Hour); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	seedRetention(t, p, "DELETE FROM audit_legal_holds")
	if n, err := PurgePayloads(t.Context(), p); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := Purge(t.Context(), p, 24*time.Hour); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestRetentionPayloadCursor(t *testing.T) {
	p := batchDatabase(t)
	seedRetention(t, p, `INSERT INTO audit_events(virtual_server,method,status) SELECT 'v','test','ok' FROM generate_series(1,501);
 INSERT INTO audit_payloads(event_id,ciphertext,expires_at) SELECT event_id,'x',now()-interval '1 day' FROM audit_events;
 INSERT INTO audit_legal_holds(event_id,reason) SELECT event_id,'case' FROM audit_events ORDER BY event_id LIMIT 500`)
	var pos position
	if n, more, err := sweep(t.Context(), p, 0, true, &pos); err != nil || n != 0 || !more {
		t.Fatal(n, more, err)
	}
	if n, more, err := sweep(t.Context(), p, 0, true, &pos); err != nil || n != 1 || more {
		t.Fatal(n, more, err)
	}
}

func TestRetentionExpansionLimit(t *testing.T) {
	p := batchDatabase(t)
	// Three 400-event operations cross the lock budget. A larger group
	// stays intact without preventing the following standalone event.
	seedRetention(t, p, `WITH groups AS MATERIALIZED (SELECT i,gen_random_uuid() op FROM generate_series(1,4) i)
 INSERT INTO audit_events(virtual_server,method,status,operation_id,ts)
 SELECT 'v','fact','ok',op,now()-interval '92 days' FROM groups
 CROSS JOIN LATERAL generate_series(1,CASE WHEN i=4 THEN 501 ELSE 400 END) n ORDER BY n,i;
 INSERT INTO audit_events(virtual_server,method,status,ts) VALUES ('v','later','ok',now()-interval '91 days')`)
	var pos position
	var total int64
	for page := 0; page < 10; page++ {
		n, more, err := sweep(t.Context(), p, 24*time.Hour, false, &pos)
		if err != nil || n > 1000 {
			t.Fatal(n, err)
		}
		total += n
		if !more {
			break
		}
	}
	if total != 1201 || pos.until != nil {
		t.Fatal(total, pos)
	}
}

// Run with -benchtime=1x. Exercise the real pacing loop while new metadata
// arrives at a nominal 2,000 rows/s. Report achieved rates, never gate CI on CPU.
func BenchmarkRetentionWithWrites(b *testing.B) {
	p := batchDatabase(b)
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for range 40 {
			seedRetention(b, p, interleaved)
		}
		seedRetention(b, p, "ANALYZE audit_events")
		var r Retention
		ctx, cancel := context.WithTimeout(b.Context(), time.Minute)
		done := make(chan struct{})
		start := time.Now()
		b.StartTimer()
		go func() {
			defer close(done)
			r.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), p, 90*24*time.Hour)
		}()
		var inserted int64
		tick := time.NewTicker(50 * time.Millisecond)
		for ctx.Err() == nil && r.metadata.sweeps.Load() == 0 {
			select {
			case <-ctx.Done():
			case <-tick.C:
				tag, err := p.Exec(ctx, `WITH ids AS MATERIALIZED (SELECT gen_random_uuid() op FROM generate_series(1,50))
 INSERT INTO audit_events(virtual_server,method,status,operation_id,request_id,stage,ts,audit_mode)
 SELECT 'v','test','started',op,op,'admission',now(),'relax' FROM ids
 UNION ALL SELECT 'v','test','ok',op,op,'outcome',now(),'relax' FROM ids`)
				if err != nil {
					cancel()
					tick.Stop()
					<-done
					b.Fatal(err)
				}
				inserted += tag.RowsAffected()
			}
		}
		tick.Stop()
		cancel()
		<-done
		b.StopTimer()
		elapsed := time.Since(start).Seconds()
		var expired int64
		if err := p.QueryRow(b.Context(), "SELECT count(*) FROM audit_events WHERE ts<now()-interval '90 days'").Scan(&expired); err != nil {
			b.Fatal(err)
		}
		if expired != 0 || r.metadata.deleted.Load() != 40000 || r.metadata.failures.Load() != 0 || inserted == 0 {
			b.Fatal(expired, r.metadata.deleted.Load(), r.metadata.failures.Load(), inserted)
		}
		b.ReportMetric(float64(inserted)/elapsed, "inserted/s")
		b.ReportMetric(40000/elapsed, "deleted/s")
	}
}

func TestRetentionPacingAndRetry(t *testing.T) {
	p := batchDatabase(t)
	j := retentionJob{stats: &retentionStats{}}
	step := func() time.Duration {
		return j.step(t.Context(), slog.New(slog.NewTextHandler(io.Discard, nil)), p, 24*time.Hour)
	}
	for _, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		if got := step(); got != want {
			t.Fatal(got, want)
		}
	}
	seedRetention(t, p, interleaved)
	if got := step(); got != 50*time.Millisecond || j.stats.deleted.Load() != 1000 || j.stats.cursorLag.Load() == 0 {
		t.Fatal(got)
	}
	before := j.pos
	seedRetention(t, p, "ALTER TABLE audit_legal_holds RENAME TO unavailable_holds")
	if step() != time.Second || step() != 2*time.Second || j.pos != before || j.stats.failures.Load() != 2 {
		t.Fatal("failed pages must retry without advancing")
	}
	seedRetention(t, p, "ALTER TABLE unavailable_holds RENAME TO audit_legal_holds")
	if got := step(); got != time.Second || j.pos.until != nil || j.backoff != 0 || j.stats.cursorLag.Load() != 0 {
		t.Fatal(got)
	}
}
