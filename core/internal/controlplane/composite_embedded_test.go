package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/embedded"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/virtual"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
)

type foregroundKey struct{}
type runtimeTrace struct{ foreground, artifacts atomic.Int64 }

func (q *runtimeTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if ctx.Value(foregroundKey{}) != nil {
		q.foreground.Add(1)
	}
	if strings.Contains(d.SQL, "SELECT a.package FROM composite_bindings") {
		q.artifacts.Add(1)
	}
	return ctx
}
func (*runtimeTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func testEmbeddedGateway(t *testing.T, a *api, s *snapshot.Syncer, blocked *interruptedREST, enable func(bool)) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	trace := &runtimeTrace{}
	cfg := a.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); pool.Close() }()
	s.Pool = pool
	budget, err := wasmpool.NewBudget(512 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := budget.Close(); err != nil || budget.Reserved() != 0 {
			t.Error(err, budget.Reserved())
		}
	}()
	m := embedded.Attach(s, budget, 1)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	wait := func(n int) {
		t.Helper()
		eventuallyWorker(t, 25*time.Second, func() bool {
			st := embedded.Report(s, m)
			return st.Ready == n && st.Pending == 0
		})
	}
	wait(2)
	snap := s.Snapshot()
	sessions := virtual.NewManager()
	defer sessions.Close()
	rec := audit.NewRuntime(ctx, pool, s.Box, slog.Default(), "")
	defer func() { cancel(); <-rec.Done() }()
	settings := snap.Audit
	settings.Mode = "relax"
	rec.SetSettings(settings)
	mux := http.NewServeMux()
	(&virtual.Handler{Snap: s, Audit: rec, Limiter: ratelimit.NewLocal(), Breakers: resilience.NewRegistry(5, time.Minute), CompositeLookup: m.Lookup, Sessions: sessions, Log: slog.Default()}).Register(mux)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), foregroundKey{}, true)))
	}))
	defer server.Close()
	client := upstream.NewClient(server.URL+"/mcp/v1/virtual/public", nil, nil)
	if _, err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	defer client.Close(ctx)
	if tools, err := client.ListTools(ctx); err != nil || len(tools) != 2 {
		t.Fatal(tools, err)
	}
	lock, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err = lock.Exec(ctx, "LOCK TABLE plugin_artifacts IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	var old composite.Invoker
	for _, p := range snap.Publications.Active {
		if p.Name == "account" {
			old = m.Lookup(p.Ticket)
		}
	}
	if old == nil {
		t.Fatal("missing account")
	}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "unrelated", "name": "Unrelated", "url": a.fixture.URL}, 201)
	rev, err := store.Revision(ctx, a.pool)
	if err != nil {
		t.Fatal(err)
	}
	eventuallyWorker(t, 5*time.Second, func() bool { return s.Snapshot().Revision >= rev })
	for _, p := range snap.Publications.Active {
		if p.Name == "account" && m.Lookup(p.Ticket) != old {
			t.Fatal("unrelated edit replaced live handle")
		}
	}
	trace.foreground.Store(0)
	for name, want := range map[string]string{"customer": "abc", "overview": "high"} {
		out, err := client.CallTool(ctx, name, json.RawMessage(`{"id":"a"}`))
		if err != nil || !strings.Contains(string(out), want) || strings.Contains(string(out), "secret") {
			t.Fatal(name, string(out), err)
		}
	}
	if n := trace.foreground.Load(); n != 0 {
		t.Fatalf("public composite calls with in-memory sessions and relax audit issued %d foreground SQL statements", n)
	}
	// A different server gets its own instance memory. It must become ready
	// using the resident verified package even with artifact reads blocked.
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "extra", "name": "Extra", "authRequired": false, "tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "extra_account"}}}, 201)
	wait(3)
	if n := trace.artifacts.Load(); n != 1 {
		t.Fatalf("expected one background artifact read across three publications, got %d", n)
	}
	t.Log("three publications, one background package read, zero foreground SQL across both public tools")
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	interrupted := make(chan error, 1)
	go func() {
		_, err := client.CallTool(ctx, "customer", json.RawMessage(`{"id":"interrupt"}`))
		interrupted <- err
	}()
	select {
	case <-blocked.started:
	case <-time.After(5 * time.Second):
		t.Fatal("missing REST step")
	}
	enable(false)
	select {
	case <-blocked.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("revocation failed to cancel REST")
	}
	select {
	case err := <-interrupted:
		if err == nil {
			t.Fatal("revoked call succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call not drained")
	}
	wait(0)
	eventuallyWorker(t, 5*time.Second, func() bool { return budget.Reserved() == 0 })
	enable(true)
	wait(3)
	if _, err := old.Invoke(ctx, nil, nil); !errors.Is(err, composite.ErrUnavailable) {
		t.Fatal("stale handle revived", err)
	}
	if blocked.attempts.Load() != 1 {
		t.Fatal("replayed request")
	}
}
