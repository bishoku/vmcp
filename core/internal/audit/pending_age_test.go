package audit

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func checkPendingAge(t *testing.T, w *Writer, count int64, age time.Duration) {
	t.Helper()
	stats := w.Stats()
	gauges := map[string]float64{}
	stats.AppendTo(gauges)
	got, ok := gauges["audit_relax_oldest_pending_seconds"]
	if !ok || stats.Pending != count || got < age.Seconds() || got >= age.Seconds()+10 || (count == 0 && got != 0) {
		t.Fatalf("want %d pending with age near %s, got %+v", count, age, stats)
	}
}

func TestRelaxOldestPendingAdvancesWithoutDraining(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	now := time.Now()
	var w *Writer
	calls := 0
	w = testWriter(func(_ context.Context, events []Event) error {
		calls++
		switch calls {
		case 1:
			// The batch is still in flight. New arrivals have earlier timestamps
			// than one another and must survive the first acknowledgement.
			w.Record(Event{Time: now.Add(-time.Minute), Status: "ok"})
			w.Record(Event{Time: now.Add(-2 * time.Minute), Status: "ok"})
			checkPendingAge(t, w, batchSize+2, 5*time.Minute)
			cancel() // drain the two queued events immediately on shutdown
		case 2:
			checkPendingAge(t, w, 2, 2*time.Minute)
		default:
			t.Errorf("unexpected write %d", calls)
		}
		return nil
	})
	for range batchSize {
		w.Record(Event{Time: now.Add(-5 * time.Minute), Status: "ok"})
	}
	w.run(ctx)
	if calls != 2 {
		t.Fatalf("writes: %d", calls)
	}
	checkPendingAge(t, w, 0, 0)
}

func TestRelaxOldestPendingAfterPartialRetry(t *testing.T) {
	now := time.Now()
	var w *Writer
	calls := 0
	w = testWriter(func(_ context.Context, events []Event) error {
		calls++
		switch calls {
		case 1:
			return &pgconn.PgError{Code: "23514"}
		case 2:
			return nil // oldest event committed
		case 3:
			return &pgconn.PgError{Code: "57P01"}
		case 4:
			checkPendingAge(t, w, 1, time.Minute)
		}
		return nil
	})
	for _, age := range []time.Duration{5 * time.Minute, time.Minute} {
		w.Record(Event{Time: now.Add(-age), Status: "ok"})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.run(ctx)
	if calls != 4 {
		t.Fatalf("writes: %d", calls)
	}
	checkPendingAge(t, w, 0, 0)
}
