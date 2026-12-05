package controlplane_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testworker"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/virtual"
	"github.com/bishoku/vmcp/core/internal/wasmworker"
	"github.com/bishoku/vmcp/core/internal/workerclient"
)

func TestCompositeWorker(t *testing.T) {
	path := os.Getenv("VMCP_TEST_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_PLUGIN to the two-tool CLI package")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a := setup(t)
	orders, payments := make(chan struct{}), make(chan struct{})
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/customer" {
			if r.URL.Query().Get("account") != "abc" {
				http.Error(w, "missing account", 400)
				return
			}
			// Both HTTP requests must arrive before either can finish.
			switch r.URL.Path {
			case "/orders":
				close(orders)
				select {
				case <-payments:
					_, _ = w.Write([]byte("3"))
				case <-r.Context().Done():
				}
			case "/payments":
				close(payments)
				select {
				case <-orders:
					_, _ = w.Write([]byte("6"))
				case <-r.Context().Done():
				}
			case "/risk":
				_, _ = w.Write([]byte(`"high"`))
			default:
				http.NotFound(w, r)
			}
			return
		}
		if r.URL.Query().Get("id") != "a" {
			http.Error(w, "missing id", 400)
			return
		}
		_, _ = w.Write([]byte(`{"account":"abc","private":"secret"}`))
	}))
	defer source.Close()
	str := map[string]string{"type": "string"}
	query := func(name string) []any {
		return []any{map[string]any{"name": name, "in": "query", "required": true, "schema": str}}
	}
	ops := []any{map[string]any{
		"name": "first", "method": "GET", "path": "/customer", "enabled": true, "readOnly": true,
		"parameters":         query("id"),
		"responseSchema":     map[string]any{"type": "object", "properties": map[string]any{"account": str, "private": str}},
		"responseFieldPaths": [][]string{{"account"}},
	}}
	rules := map[string]any{"first": map[string]bool{"readOnly": true}}
	bindings := []store.CompositeBinding{{Dependency: "customer", Upstream: "source", Operation: "first"}}
	for _, name := range []string{"orders", "payments", "risk"} {
		typ := "integer"
		if name == "risk" {
			typ = "string"
		}
		ops = append(ops, map[string]any{"name": name, "method": "GET", "path": "/" + name, "enabled": true, "readOnly": true,
			"parameters":     query("account"),
			"responseSchema": map[string]string{"type": typ}})
		rules[name] = map[string]bool{"readOnly": true}
		bindings = append(bindings, store.CompositeBinding{Dependency: name, Upstream: "source", Operation: name})
	}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "source", "name": "Source", "kind": "rest", "url": source.URL, "rest": map[string]any{"allowInsecureHttp": true, "operations": ops}}, 201)
	security := "/api/v1/upstreams/source/invocation-security"
	old := a.want("GET", security, nil, 200)
	a.want("PUT", security, map[string]any{"upstreamId": old["upstreamId"], "revision": old["revision"], "policy": map[string]any{"tools": rules}}, 200)
	v := upload(t, a, token, tenantUpload, raw, 201)
	d := draft(v.ID)
	d.Tools[1].Bindings = bindings
	a.want("POST", composites, d, 201)
	enable := func(on bool) { a.want("PATCH", "/api/v1/upstreams/summary", map[string]any{"enabled": on}, 200) }
	enable(true)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{
		"slug": "public", "name": "Public", "authRequired": false,
		"tools": []map[string]string{
			{"upstream": "summary", "tool": "account", "alias": "customer"},
			{"upstream": "summary", "tool": "overview", "alias": "overview"},
		},
	}, 201)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &snapshot.Syncer{Pool: a.pool, Box: a.control.Store.Box, Log: slog.Default(), PollInterval: 100 * time.Millisecond}
	m := workerclient.Attach(s, testworker.Start(t, wasmworker.New()))
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	wait := func(n int) {
		t.Helper()
		for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			snap, err := s.AuthorizedSnapshot()
			if err == nil && len(snap.Publications.Active) == n {
				return
			}
		}
		t.Fatalf("expected %d active publications", n)
	}
	wait(0)
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	wait(2)
	sessions := virtual.NewManager()
	defer sessions.Close()
	rec := audit.NewRuntime(ctx, a.pool, s.Box, slog.Default(), "")
	defer func() { cancel(); <-rec.Done() }()
	snap, err := s.AuthorizedSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	rec.SetSettings(snap.Audit)
	mux := http.NewServeMux()
	(&virtual.Handler{Snap: s, Audit: rec, Limiter: ratelimit.NewLocal(), Breakers: resilience.NewRegistry(5, time.Minute), CompositeWorker: m.Lookup, Sessions: sessions, Log: slog.Default()}).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := upstream.NewClient(server.URL+"/mcp/v1/virtual/public", nil, nil)
	if _, err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	defer client.Close(ctx)
	tools, err := client.ListTools(ctx)
	if err != nil || len(tools) != 2 {
		t.Fatal(tools, err)
	}
	// Prevent all artifact reads while both warm tools run. Any lazy package
	// lookup would block and fail the invocation deadline.
	locked, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Rollback(ctx)
	if _, err := locked.Exec(ctx, "LOCK TABLE plugin_artifacts IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	overview, err := client.CallTool(ctx, "overview", json.RawMessage(`{"id":"a"}`))
	if err != nil || !strings.Contains(string(overview), `"orders":3`) || !strings.Contains(string(overview), `"overdue":6`) || !strings.Contains(string(overview), `"risk":"high"`) {
		t.Fatal(string(overview), err)
	}
	call := func() (json.RawMessage, error) {
		return client.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`))
	}
	out, err := call()
	if err != nil || !strings.Contains(string(out), `"account":"abc"`) || strings.Contains(string(out), "secret") {
		t.Fatal(string(out), err)
	}
	if err := locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// Lose one receipt without changing the database revision. The other
	// publication stays available while the manager withdraws and prepares it.
	for _, p := range snap.Publications.Active {
		if p.Exposed != "customer" {
			continue
		}
		old := m.Lookup(p.Ticket)
		if old == nil {
			t.Fatal("missing receipt")
		}
		if err := old.Release(ctx); err != nil {
			t.Fatal(err)
		}
		if out, err := call(); err == nil && strings.Contains(string(out), "abc") {
			t.Fatal("lost receipt accepted")
		}
		wait(1)
		wait(2)
		if fresh := m.Lookup(p.Ticket); fresh == nil || fresh == old {
			t.Fatal("receipt was not replaced")
		}
		if out, err := call(); err != nil || !strings.Contains(string(out), "abc") {
			t.Fatal(string(out), err)
		}
	}
	enable(false)
	wait(0)
	if out, err := call(); err == nil && strings.Contains(string(out), "abc") {
		t.Fatal("withdrawn publication still callable")
	}
}
