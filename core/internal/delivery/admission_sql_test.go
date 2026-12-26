package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type admissionQueries struct {
	count atomic.Int64
	after func()
}

func (q *admissionQueries) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	q.count.Add(1)
	return ctx
}
func (q *admissionQueries) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
	if f := q.after; f != nil {
		q.after = nil
		f()
	}
}

func tracedStore(t *testing.T) (*Store, *admissionQueries) {
	t.Helper()
	ctx := t.Context()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	queries := new(admissionQueries)
	cfg.ConnConfig.Tracer = queries
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return &Store{Pool: pool, Box: box}, queries
}

func TestAdmissionSQLBudgetAndOwnership(t *testing.T) {
	ctx := t.Context()
	s, queries := tracedStore(t)
	pool := s.Pool
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO sessions(id,virtual_server,key_slug,protocol_version) VALUES('s','v','','2025-06-18')`)
	begin := func() (Operation, error) { return s.Begin(ctx, "s", "42", "v", []byte("principal")) }
	queries.count.Store(0)
	op, err := begin()
	if err != nil {
		t.Fatal(err)
	}
	if n := queries.count.Load(); n != 1 {
		t.Fatalf("admission including owner used %d queries, want 1", n)
	}
	if err := s.Claim(ctx, "s", op.Stream, UUID()); !errors.Is(err, ErrCapacity) {
		t.Fatalf("initial owner lost: %v", err)
	}
	s.Release(ctx, op.Stream, op.StreamOwner)
	resumed := UUID()
	if err := s.Claim(ctx, "s", op.Stream, resumed); err != nil {
		t.Fatal(err)
	}
	s.Release(ctx, op.Stream, op.StreamOwner)
	if err := s.Claim(ctx, "s", op.Stream, UUID()); !errors.Is(err, ErrCapacity) {
		t.Fatalf("stale release displaced resumed owner: %v", err)
	}
	queries.count.Store(0)
	if _, err := begin(); !errors.Is(err, ErrCapacity) {
		t.Fatalf("live duplicate: %v", err)
	}

	if n := queries.count.Load(); n != 1 {
		t.Fatalf("live duplicate entered recovery: %d statements", n)
	}

	// Simulate the periodic purge winning after the first statement.
	exec(`UPDATE mcp_operations SET lease_until=now()-interval '1 second' WHERE id=$1`, op.ID)
	queries.after = func() {
		if err := s.Purge(ctx); err != nil {
			t.Fatal(err)
		}
	}
	op, err = begin()
	if err != nil {
		t.Fatalf("reclaim after concurrent purge: %v", err)
	}

	// Force stream creation to fail after reclaiming the expired request.
	// Both the replacement and abandonment must roll back.
	exec(`UPDATE mcp_operations SET lease_until=now()-interval '1 second' WHERE id=$1`, op.ID)
	exec(`ALTER TABLE mcp_streams ADD CONSTRAINT reject_stream CHECK(false) NOT VALID`)
	if _, err := begin(); err == nil {
		t.Fatal("failed stream creation accepted")
	}
	exec(`ALTER TABLE mcp_streams DROP CONSTRAINT reject_stream`)
	var state string
	if err := pool.QueryRow(ctx, `SELECT state FROM mcp_operations WHERE id=$1`, op.ID).Scan(&state); err != nil || state != "running" {
		t.Fatalf("failed reclaim changed state: %q %v", state, err)
	}

	// Race several clients before the periodic purge has run.
	start := make(chan struct{})
	const clients = 8
	results := make(chan error, clients)
	for range clients {
		go func() { <-start; _, err := begin(); results <- err }()
	}
	close(start)
	wins := 0
	for range clients {
		if err := <-results; err == nil {
			wins++
		} else if !errors.Is(err, ErrCapacity) {
			t.Error(err)
		}
	}
	if wins != 1 {
		t.Fatalf("got %d replacement workers", wins)
	}
	var abandoned, live, streams int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='abandoned' AND id=$1),
        count(*) FILTER (WHERE state='running' AND id<>$1),
        (SELECT count(*) FROM mcp_streams WHERE owner IS NOT NULL AND lease_until>now())
        FROM mcp_operations`, op.ID).Scan(&abandoned, &live, &streams); err != nil || abandoned != 1 || live != 1 || streams != 3 {
		t.Fatalf("abandoned=%d live=%d owned streams=%d err=%v", abandoned, live, streams, err)
	}
}

func TestAppendSQLBudgetAndAtomicity(t *testing.T) {
	ctx := t.Context()
	s, q := tracedStore(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO sessions(id,virtual_server,key_slug,protocol_version) VALUES('s','v','','2025-06-18')")
	op, err := s.Begin(ctx, "s", "42", "v", []byte("principal"))
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("message")
	exec("ALTER TABLE mcp_events ADD CONSTRAINT reject_terminal CHECK (NOT terminal)")
	if err := s.Append(ctx, op, payload, true); err == nil || errors.Is(err, ErrCapacity) {
		t.Fatalf("expected insert failure, got %v", err)
	}
	exec("ALTER TABLE mcp_events DROP CONSTRAINT reject_terminal")
	q.count.Store(0)
	for range 254 {
		if err := s.Append(ctx, op, payload, false); err != nil {
			t.Fatal(err)
		}
	}
	if n := q.count.Load(); n != 254 {
		t.Fatalf("254 progress writes used %d statements", n)
	}
	for _, terminal := range []bool{false, true} {
		start := make(chan struct{})
		results := make(chan error, 8)
		q.count.Store(0)
		for range cap(results) {
			go func() { <-start; results <- s.Append(ctx, op, payload, terminal) }()
		}
		close(start)
		wins := 0
		for range cap(results) {
			if err := <-results; err == nil {
				wins++
			} else if !errors.Is(err, ErrCapacity) {
				t.Fatal(err)
			}
		}
		if n := q.count.Load(); wins != 1 || n != 8 {
			t.Fatalf("terminal=%v: %d accepted, %d statements", terminal, wins, n)
		}
	}
	var valid bool
	err = s.Pool.QueryRow(ctx, `SELECT state='done' AND event_count=256 AND event_count=count(*)
 AND event_bytes=sum(octet_length(payload)) AND count(*) FILTER(WHERE terminal)=1
 FROM mcp_operations o JOIN mcp_streams s ON s.operation_id=o.id JOIN mcp_events e ON e.stream_id=s.id
 WHERE o.id=$1 GROUP BY o.id`, op.ID).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("event totals disagree: %v", err)
	}
}
