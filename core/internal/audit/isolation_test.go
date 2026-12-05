package audit

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestStrictGroupLimits(t *testing.T) {
	q := batchEvents(t, 65)
	if strictGroupSize(q) != 64 {
		t.Fatal("count limit")
	}
	q[0].reserved = batchTargetBytes / 2
	q[1].reserved = batchTargetBytes / 2
	q[2].reserved = 1
	if strictGroupSize(q) != 2 {
		t.Fatal("byte limit")
	}
	q[0].reserved = batchTargetBytes + 1
	if strictGroupSize(q) != 1 {
		t.Fatal("large first entry cannot make progress")
	}
}

func TestIsolationBoundsDatabaseWork(t *testing.T) {
	bad := &pgconn.PgError{Code: "23514"}
	entries := make([]int, 64)
	for i := range entries {
		entries[i] = i
	}
	calls, finished := 0, 0
	err := resolveGroup(t.Context(), entries, bad, func(_ context.Context, g []int) error {
		calls++
		if slices.Contains(g, 37) {
			return bad
		}
		return nil
	}, func(g []int, err error) {
		for _, v := range g {
			if finished != v || (err != nil) != (v == 37) {
				t.Fatal("incorrect acknowledgement", v, err)
			}
			finished++
		}
	})
	if err != nil || calls != 12 || finished != 64 {
		t.Fatal(err, calls, finished)
	}
	for _, failure := range []error{context.DeadlineExceeded, &pgconn.PgError{Code: "53100"}, &pgconn.PgError{Code: "08006"}, &pgconn.PgError{Code: "40001"}, &pgconn.PgError{Code: "P0001", Message: "unrelated trigger failure"}} {
		finished = 0
		err := resolveGroup(t.Context(), entries, failure, func(context.Context, []int) error { t.Fatal("shared failure fanned out"); return nil }, func(g []int, err error) {
			if !errors.Is(err, failure) {
				t.Fatal(err)
			}
			finished += len(g)
		})
		if !errors.Is(err, failure) || finished != len(entries) {
			t.Fatal(err, finished)
		}
	}
}

func TestIsolationStopsAtSharedDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bad := &pgconn.PgError{Code: "23505"}
	var saved, unresolved []int
	calls := 0
	err := resolveGroup(ctx, []int{1, 2, 3, 4}, bad, func(_ context.Context, g []int) error {
		calls++
		if len(g) > 1 {
			return bad
		}
		cancel()
		return nil
	}, func(g []int, err error) {
		if err == nil {
			saved = append(saved, g...)
			return
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		unresolved = append(unresolved, g...)
	})
	if !errors.Is(err, context.Canceled) || calls != 2 || !slices.Equal(saved, []int{1}) || !slices.Equal(unresolved, []int{2, 3, 4}) {
		t.Fatal(err, calls, saved, unresolved)
	}
}

func TestRelaxIsolatesAfterOutageAndRetriesOnlyUnresolved(t *testing.T) {
	var attempts [][]string
	w := testWriter(func(_ context.Context, events []Event) error {
		var names []string
		for _, e := range events {
			names = append(names, e.Method)
		}
		attempts = append(attempts, names)
		switch len(attempts) {
		case 1:
			return &pgconn.PgError{Code: "53100"}
		case 5:
			return &pgconn.PgError{Code: "08006"}
		}
		if slices.Contains(names, "invalid") {
			return &pgconn.PgError{Code: "23514"}
		}
		return nil
	})
	for _, name := range []string{"first", "invalid", "last", "end"} {
		w.Record(Event{Method: name, Status: "ok"})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.run(ctx)
	want := [][]string{{"first", "invalid", "last", "end"}, {"first", "invalid", "last", "end"}, {"first", "invalid"}, {"first"}, {"invalid"}, {"invalid", "last", "end"}, {"invalid"}, {"last", "end"}}
	if !slices.EqualFunc(attempts, want, slices.Equal[[]string]) {
		t.Fatalf("attempts %v", attempts)
	}
	if s := w.Stats(); s.DeadLetters != 4 || s.Dropped != 1 || s.Pending != 0 || s.PendingBytes != 0 {
		t.Fatal(s)
	}
}
