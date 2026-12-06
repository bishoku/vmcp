package audit

import (
	"context"
	"fmt"
	"testing"

	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/bishoku/vmcp/core/migrations/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func batchDatabase(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := testdb.New(t)
	ctx := context.Background()
	if err := migrations.Apply(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
func batchEvents(t testing.TB, n int) []*persistReq {
	t.Helper()
	out := make([]*persistReq, n)
	for i := range out {
		e, err := Prepare(Event{Stage: "event", Status: "ok", Method: "batch-test", Revision: 1})
		if err != nil {
			t.Fatal(err)
		}
		out[i] = &persistReq{event: e, done: make(chan error, 1)}
	}
	return out
}
func TestBatchAtomicityIdempotencyAndFallback(t *testing.T) {
	pool := batchDatabase(t)
	ctx := context.Background()
	batch := batchEvents(t, 4)
	if err := persistBatch(ctx, pool, batch); err != nil {
		t.Fatal(err)
	}
	if err := persistBatch(ctx, pool, batch); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("duplicate batch: %d %v", count, err)
	}
	// A database constraint error after a valid insert must roll the entire batch back.
	bad := batchEvents(t, 2)
	// Use the lifecycle uniqueness constraint, not event-id conflict (which is idempotent).
	op, _ := NewID()
	for _, r := range bad {
		r.event.OperationID = op
		r.event.Stage = "admission"
		r.event.Status = "started"
	}
	if err := persistBatch(ctx, pool, bad); err == nil {
		t.Fatal("conflicting lifecycle batch accepted")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("partial batch persisted: %d %v", count, err)
	}
	// Existing fallback acknowledges valid peers independently of an invalid event.
	peers := batchEvents(t, 2)
	peers[1].event.Status = "invalid"
	d := NewDurable(pool, nil)
	d.pendingBatch = append([]*persistReq(nil), peers...) // The writer owns and clears its queue.
	d.flushing = true
	d.flushPendingBatches()
	if err := <-peers[0].done; err != nil {
		t.Fatal(err)
	}
	if err := <-peers[1].done; err == nil {
		t.Fatal("invalid peer accepted")
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&count); err != nil || count != 5 {
		t.Fatalf("fallback: %d %v", count, err)
	}
}

// Sequential reference retains the pre-optimization transaction/commit semantics.
func sequentialBatch(ctx context.Context, pool *pgxpool.Pool, batch []*persistReq) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
		return err
	}
	for _, r := range batch {
		if err = Insert(ctx, tx, r.event); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func BenchmarkAuditBatch(b *testing.B) {
	pool := batchDatabase(b)
	ctx := context.Background()
	for _, size := range []int{8, 64} {
		for _, pipelined := range []bool{false, true} {
			b.Run(fmt.Sprintf("events=%d/pipeline=%t", size, pipelined), func(b *testing.B) {
				b.ReportAllocs()
				b.ReportMetric(float64(size), "events/batch")
				for b.Loop() {
					b.StopTimer()
					batch := batchEvents(b, size)
					b.StartTimer()
					var err error
					if pipelined {
						err = persistBatch(ctx, pool, batch)
					} else {
						err = sequentialBatch(ctx, pool, batch)
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

type countingJournal struct {
	Sink
	calls int
}

func (q *countingJournal) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	q.calls++
	return q.Sink.Exec(ctx, sql, args...)
}

func TestRelaxSingleStatementAndReplayIsolation(t *testing.T) {
	pool := batchDatabase(t)
	q := &countingJournal{Sink: pool}
	var events []Event
	for _, r := range batchEvents(t, batchSize) {
		r.event.Mode = "relax"
		events = append(events, r.event)
	}
	for i := 1; i <= 2; i++ {
		if err := InsertBatch(t.Context(), q, events); err != nil || q.calls != i {
			t.Fatalf("flush %d: calls=%d err=%v", i, q.calls, err)
		}
	}
	w := testWriter(nil)
	w.pool = pool
	fresh := batchEvents(t, 2)
	bad := fresh[0].event
	bad.Method = "different"
	w.Record(fresh[0].event)
	w.Record(bad)
	w.Record(fresh[1].event)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.run(ctx)
	if s := w.Stats(); s.Dropped != 1 || s.DeadLetters != 1 || s.Pending != 0 || s.PendingBytes != 0 {
		t.Fatalf("isolation: %+v", s)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events").Scan(&n); err != nil || n != batchSize+2 {
		t.Fatalf("rows=%d err=%v", n, err)
	}
}
