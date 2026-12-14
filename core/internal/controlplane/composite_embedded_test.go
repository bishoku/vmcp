package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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

func testEmbeddedGateway(t *testing.T, a *api, s *snapshot.Syncer, blocked *interruptedREST, enable func(bool), rollout versionSwitch, changeSettings func() int) {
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
	if st := embedded.Report(s, nil); st.Configured || st.Ready != 0 || st.Reasons["disabled"] != 2 {
		t.Fatal(st)
	}
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	wait := func(n int) {
		t.Helper()
		defer func() {
			if t.Failed() {
				t.Logf("wanted %d active publications, got %d, embedded status %+v", n, len(s.Snapshot().Publications.Active), embedded.Report(s, m))
			}
		}()
		awaitEmbedded(t, 25*time.Second, func() bool {
			st := embedded.Report(s, m)
			return st.Ready == n && st.Pending == 0 && len(s.Snapshot().Publications.Active) == n
		})
	}
	wait(2)
	// A second gateway has room for exactly the two original warm pools.
	// Use its own connection pool so the SQL trace measures one gateway.
	small := &snapshot.Syncer{Pool: a.pool, Box: s.Box, Log: s.Log, PollInterval: 100 * time.Millisecond}
	limited, err := wasmpool.NewBudget(128 << 20)
	if err != nil {
		t.Fatal(err)
	}
	other := embedded.Attach(small, limited, 1)
	otherCtx, stop := context.WithCancel(ctx)
	defer stop()
	if err := small.Start(otherCtx); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); other.Run(otherCtx) }()
	defer func() {
		stop()
		<-stopped
		if err := limited.Close(); err != nil {
			t.Error(err)
		}
	}()
	awaitEmbedded(t, 25*time.Second, func() bool { return len(small.Snapshot().Publications.Active) == 2 })
	originalSmall := small.Snapshot()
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
	awaitEmbedded(t, 5*time.Second, func() bool { return s.Snapshot().Revision >= rev })
	for _, p := range snap.Publications.Active {
		if p.Name == "account" && m.Lookup(p.Ticket) != old {
			t.Fatal("unrelated edit replaced live handle")
		}
	}
	quotaPath := "/api/v1/upstreams/source/rest-quota"
	h, q := a.expect(200, "GET", quotaPath, nil)
	if code, _, out := a.do("PUT", quotaPath, map[string]any{"upstreamId": q["upstreamId"], "concurrent": 3, "perMinute": 120}, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
		t.Fatal(code, out)
	}
	awaitEmbedded(t, 5*time.Second, func() bool {
		active := s.Snapshot().Publications.Active
		if len(active) != 2 {
			return false
		}
		for _, p := range active {
			if s.Snapshot().Upstreams[p.Dependencies["customer"].Target].RESTQuota.Concurrent != 3 {
				return false
			}
			if p.Name == "account" && m.Lookup(p.Ticket) != old {
				t.Fatal("quota update replaced pool")
			}
		}
		return true
	})
	trace.foreground.Store(0)
	for name, want := range map[string]string{"customer": "abc", "overview": "high"} {
		out, err := client.CallTool(ctx, name, json.RawMessage(`{"id":"a"}`))
		if name == "overview" && (!strings.Contains(string(out), `"orders":3`) || !strings.Contains(string(out), `"overdue":6`)) {
			t.Fatal(string(out), err)
		}
		if err != nil || !strings.Contains(string(out), want) || strings.Contains(string(out), "secret") {
			t.Fatal(name, string(out), err)
		}
	}
	if n := trace.foreground.Load(); n != 0 {
		t.Fatalf("public composite calls with in-memory sessions and relax audit issued %d foreground SQL statements", n)
	}
	// A different server gets its own instance memory. It must become ready
	// using the resident verified package even with artifact reads blocked.
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "extra", "name": "Extra", "upstreamMetadata": map[string]any{"source": map[string]string{"channelCode": "APP"}}, "authRequired": false, "tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "extra_account"}}}, 201)
	wait(3)
	awaitEmbedded(t, 10*time.Second, func() bool {
		st := embedded.Report(small, other)
		return st.Ready == 2 && st.Pending == 1 && st.Reasons["capacity"] == 1
	})
	for _, p := range originalSmall.Publications.Active {
		if other.Lookup(p.Ticket) == nil {
			t.Fatal("capacity pressure displaced an existing publication")
		}
	}
	if n := trace.artifacts.Load(); n != 1 {
		t.Fatalf("expected one background artifact read across three publications, got %d", n)
	}
	t.Log("on the traced gateway, three publications, one background package read, zero foreground SQL across both public tools")
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	timeout := changeSettings()
	awaitEmbedded(t, 25*time.Second, func() bool {
		next := small.Snapshot()
		if len(next.Publications.Active) != 2 || len(next.Publications.Pending) != 1 {
			return false
		}
		for _, p := range next.Publications.Active {
			if p.Settings.TimeoutMS != timeout {
				return false
			}
		}
		return embedded.Report(small, other).Reasons["capacity"] == 1
	})
	for _, p := range originalSmall.Publications.Active {
		if other.Lookup(p.Ticket) != nil {
			t.Fatal("limited gateway retained old settings")
		}
	}
	awaitEmbedded(t, 25*time.Second, func() bool {
		active := s.Snapshot().Publications.Active
		if len(active) != 3 {
			return false
		}
		for _, p := range active {
			if p.Settings.TimeoutMS != timeout {
				return false
			}
		}
		return true
	})
	for _, p := range snap.Publications.Active {
		if m.Lookup(p.Ticket) != nil {
			t.Fatal("old settings still callable")
		}
	}
	if _, err := old.Invoke(ctx, nil, nil); !errors.Is(err, composite.ErrUnavailable) {
		t.Fatal("old settings handle survived", err)
	}
	old = nil
	for _, p := range s.Snapshot().Publications.Active {
		if p.Exposed == "customer" {
			old = m.Lookup(p.Ticket)
		}
	}
	if old == nil {
		t.Fatal("missing replacement")
	}
	if out, err := client.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`)); err != nil || !strings.Contains(string(out), "abc") {
		t.Fatal(string(out), err)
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
	awaitEmbedded(t, 5*time.Second, func() bool {
		return budget.Reserved() == 0 && limited.Reserved() == 0 && embedded.Report(small, other).Ready == 0
	})
	enable(true)
	wait(3)
	awaitEmbedded(t, 25*time.Second, func() bool { st := embedded.Report(small, other); return st.Ready == 2 && st.Reasons["capacity"] == 1 })
	if _, err := old.Invoke(ctx, nil, nil); !errors.Is(err, composite.ErrUnavailable) {
		t.Fatal("stale handle revived", err)
	}
	if blocked.attempts.Load() != 1 {
		t.Fatal("replayed request")
	}

	rollout.exercise(t, ctx, s, m, budget, client, trace)
}

type versionSwitch struct {
	original, next, invalid string
	selectVersion           func(string)
	disableWarmup           func()
}

func (v versionSwitch) exercise(t *testing.T, ctx context.Context, s *snapshot.Syncer, m *embedded.Manager, b *wasmpool.Budget, client *upstream.Client, trace *runtimeTrace) {
	ready := func(id string) composite.Invoker {
		var inv composite.Invoker
		awaitEmbedded(t, 35*time.Second, func() bool {
			active := s.Snapshot().Publications.Active
			if len(active) != 3 {
				return false
			}
			for _, p := range active {
				if p.PluginID != id || m.Lookup(p.Ticket) == nil {
					return false
				}
				if p.Exposed == "customer" {
					inv = m.Lookup(p.Ticket)
				}
			}
			return inv != nil
		})
		return inv
	}
	stale := func(inv composite.Invoker) {
		t.Helper()
		if _, err := inv.Invoke(ctx, nil, nil); !errors.Is(err, composite.ErrUnavailable) {
			t.Fatal("retired handle accepted", err)
		}
	}
	call := func() {
		t.Helper()
		before := trace.foreground.Load()
		out, err := client.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`))
		if err != nil || !strings.Contains(string(out), "abc") || trace.foreground.Load() != before {
			t.Fatal("unexpected result or foreground SQL", string(out), err)
		}
	}
	old := ready(v.original)
	// Model a host callback that observes cancellation but needs time to
	// unwind. Its instance must stay reserved while the new version serves.
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	done := make(chan error, 1)
	go func() {
		_, err := old.Invoke(ctx, json.RawMessage(`{"id":"a"}`), func(step context.Context, _ []composite.Call) ([]json.RawMessage, error) {
			close(entered)
			<-step.Done()
			close(canceled)
			<-release
			return nil, step.Err()
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("missing old callback")
	}
	v.selectVersion(v.next)
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("old callback was not canceled")
	}
	stale(old)
	next := ready(v.next)
	// Measure before calling. Borrowing can trigger an extra minIdle refill.
	awaitEmbedded(t, 5*time.Second, func() bool { return b.WarmTarget() == 384<<20 && b.Reserved() == 448<<20 })
	call()
	unblock()
	select {
	case err := <-done:
		if !errors.Is(err, composite.ErrUnavailable) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retired call did not exit")
	}
	// Explicit zero overrides the positive deployment default on the same
	// published version. Wait for the new snapshot before testing the handle.
	v.disableWarmup()
	awaitEmbedded(t, 35*time.Second, func() bool {
		active := s.Snapshot().Publications.Active
		if len(active) != 3 || b.WarmTarget() != 0 || b.Reserved() != 0 {
			return false
		}
		for _, p := range active {
			if p.Settings.Pool.MinIdle == nil || *p.Settings.Pool.MinIdle != 0 {
				return false
			}
		}
		return true
	})
	stale(next)
	next = ready(v.next)
	call()
	reads := trace.artifacts.Load()
	v.selectVersion(v.invalid)
	awaitEmbedded(t, 35*time.Second, func() bool {
		st := embedded.Report(s, m)
		return st.Ready == 0 && st.Reasons["reset"] == 3 && b.Reserved() == 0 && b.WarmTarget() == 0
	})
	if n := trace.artifacts.Load() - reads; n != 1 {
		t.Fatalf("reset rejection read the same package %d times", n)
	}
	stale(next)
	if tools, err := client.ListTools(ctx); err != nil || len(tools) != 0 {
		t.Fatal("failed version exposed tools", tools, err)
	}
	v.selectVersion(v.original)
	restored := ready(v.original)
	// Only the three fresh warm reservations may survive rollback.
	awaitEmbedded(t, 5*time.Second, func() bool { return b.Reserved() == 192<<20 && b.WarmTarget() == 192<<20 })
	if restored == old {
		t.Fatal("rollback revived old instance")
	}
	stale(old)
	stale(next)
	call()
}
