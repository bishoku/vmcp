package controlplane_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testworker"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/virtual"
	"github.com/bishoku/vmcp/core/internal/wasmworker"
	"github.com/bishoku/vmcp/core/internal/workerclient"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

func TestCompositeWorker(t *testing.T) { exerciseWorker(t, false, nil) }

// Go caches the process root pool. Use a fresh Linux process so a previous
// test cannot populate it before the private CA bundle is installed.
func TestCompositeWorkerSystemRoots(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("VMCP_TEST_PLUGIN") == "" || os.Getenv("VMCP_TEST_DATABASE_URL") == "" {
		t.Skip("requires Linux, a CLI package and PostgreSQL")
	}
	if os.Getenv("VMCP_TEST_ROOT_CHILD") == "1" {
		exerciseWorker(t, true, nil)
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCompositeWorkerSystemRoots$", "-test.v")
	cmd.Env = append(os.Environ(), "VMCP_TEST_ROOT_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("private system CA: %v\n%s", err, out)
	}
}

func exerciseWorker(t *testing.T, systemRoots bool, failures *interruptedREST) {
	exerciseComposite(t, systemRoots, failures, false)
}
func TestEmbeddedComposite(t *testing.T) {
	exerciseComposite(t, false, &interruptedREST{started: make(chan struct{}, 1), stopped: make(chan struct{}, 1)}, true)
}
func exerciseComposite(t *testing.T, systemRoots bool, failures *interruptedREST, local bool) {
	path := os.Getenv("VMCP_TEST_PLUGIN")
	if local {
		path = os.Getenv("VMCP_TEST_RESET_PLUGIN")
	}
	if path == "" {
		t.Skip("set VMCP_TEST_PLUGIN to the two-tool CLI package")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ca := newPKI(t, "Internal REST CA")
	if systemRoots {
		dir := t.TempDir()
		bundle := filepath.Join(dir, "roots.pem")
		if err := os.WriteFile(bundle, []byte(ca.caPEM), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SSL_CERT_FILE", bundle)
		t.Setenv("SSL_CERT_DIR", dir)
	}
	a := setup(t)
	orders, payments := make(chan struct{}), make(chan struct{})
	source := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failures != nil && failures.serve(r) {
			return
		}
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
	// The upstream CA belongs only to the gateway. The worker connection
	// uses an unrelated CA and never receives the REST trust bundle.

	_, _, cert := ca.leaf(t, "source", nil, []net.IP{net.ParseIP("127.0.0.1")}, false)
	source.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	source.StartTLS()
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
	provider := map[string]any{"slug": "source", "name": "Source", "kind": "rest", "url": source.URL, "rest": map[string]any{"operations": ops}}
	if !systemRoots {
		provider["tls"] = map[string]any{"caPem": ca.caPEM}
	}
	a.want("POST", "/api/v1/upstreams", provider, 201)
	security := "/api/v1/upstreams/source/invocation-security"
	old := a.want("GET", security, nil, 200)
	a.want("PUT", security, map[string]any{"upstreamId": old["upstreamId"], "revision": old["revision"], "policy": map[string]any{"tools": rules}}, 200)
	v := upload(t, a, token, tenantUpload, raw, 201)
	if failures != nil {
		cfg := v.Configuration
		cfg.Settings.TimeoutMS = 20000
		if v.SourceCheck == "go-stateless-c0" {
			cfg.Settings.Mode = "pooled"
			cfg.Settings.AcceptSharedState = true
			cfg.Settings.Pool = &plugins.Pool{Instances: 1, Waiting: 1, IdleSeconds: 60, LifetimeSeconds: 300, Uses: 100}
		}
		if code, _, out := a.do("PUT", "/api/v1/plugins/"+v.ID, cfg, map[string]string{"If-Match": `"1"`}); code != 200 {
			t.Fatal(code, out)
		}
		a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "ordinary", "name": "Ordinary", "authRequired": false, "tools": []map[string]string{{"upstream": "source", "tool": "first", "alias": "customer"}}}, 201)
	}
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
	if local {
		testEmbeddedGateway(t, a, s, failures, enable)
		return
	}
	var process *faultWorker
	var transport *workerwire.Client
	if failures != nil {
		process = startFaultWorker(t)
		transport = process.client
	} else {
		transport = testworker.Start(t, wasmworker.New())
	}
	m := workerclient.Attach(s, transport)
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
	if st := workerclient.Report(s, nil); st.Configured || st.Reasons["disabled"] != 2 || st.Ready != 0 {
		t.Fatal(st)
	}
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	defer func() { cancel(); <-done }()
	wait(2)
	for end := time.Now().Add(6 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		st := workerclient.Report(s, m)
		if st.Ready == 2 && st.Pending == 0 && st.Probe == "ok" && st.Capacity != nil && st.Capacity.Modules == 1 && st.Capacity.ReservedMiB == 128 {
			break
		}
		if time.Now().After(end) {
			t.Fatal(st)
		}
	}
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
	(&virtual.Handler{Snap: s, Audit: rec, Limiter: ratelimit.NewLocal(), Breakers: resilience.NewRegistry(5, time.Minute), CompositeLookup: func(ticket composite.Ticket) composite.Invoker {
		if r := m.Lookup(ticket); r != nil {
			return r
		}
		return nil
	}, Sessions: sessions, Log: slog.Default()}).Register(mux)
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
	if failures != nil {
		failures.exercise(t, a, process, s, m, client, server.URL)
		return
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
	// Advance the global revision while artifact reads are impossible. Both
	// aliases must survive the first new snapshot with the original receipts.
	receipts := map[composite.Ticket]*workerwire.Remote{}
	for _, p := range snap.Publications.Active {
		receipts[p.Ticket] = m.Lookup(p.Ticket)
	}
	awaitRevision := func() {
		t.Helper()
		rev, err := store.Revision(ctx, a.pool)
		if err != nil || rev <= snap.Revision {
			t.Fatal(rev, err)
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			next, err := s.AuthorizedSnapshot()
			if err == nil && next.Revision >= rev {
				snap = next
				return
			}
		}
		t.Fatal("snapshot did not advance")
	}
	unchanged := func() {
		t.Helper()
		awaitRevision()
		if len(snap.Publications.Active) != 2 {
			t.Fatal("publication disappeared on unrelated edit")
		}
		for _, p := range snap.Publications.Active {
			if p.Revision != snap.Revision || receipts[p.Ticket] == nil || m.Lookup(p.Ticket) != receipts[p.Ticket] {
				t.Fatal("worker receipt changed", p.Exposed)
			}
		}
	}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "unrelated", "name": "Unrelated", "url": a.fixture.URL}, 201)
	unchanged()
	quotaPath := "/api/v1/upstreams/source/composite-quota"
	h, q := a.expect(200, "GET", quotaPath, nil)
	if code, _, out := a.do("PUT", quotaPath, map[string]any{"upstreamId": q["upstreamId"], "concurrent": 3, "perMinute": 120}, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
		t.Fatal(code, out)
	}
	unchanged()
	for _, p := range snap.Publications.Active {
		if p.Dependencies["customer"].Quota.Concurrent != 3 {
			t.Fatal("reused stale gateway plan")
		}
	}
	if tools, err := client.ListTools(ctx); err != nil || len(tools) != 2 {
		t.Fatal(tools, err)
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
	metrics := map[string]float64{}
	workerclient.AppendTo(metrics, s, m)
	if metrics["composite_invoke_ok_total"] != 2 || metrics["composite_prepare_total"] != 2 || metrics["composite_publications_ready"] != 2 {
		t.Fatal(metrics)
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
		if st := workerclient.Report(s, m); st.Ready != 1 || st.Reasons["receipt"] != 1 {
			t.Fatal(st)
		}
		wait(2)
		workerclient.AppendTo(metrics, s, m)
		if metrics["composite_leases_lost_total"] != 1 || metrics["composite_renew_receipt_total"] != 1 {
			t.Fatal(metrics)
		}
		if fresh := m.Lookup(p.Ticket); fresh == nil || fresh == old {
			t.Fatal("receipt was not replaced")
		}
		if out, err := call(); err != nil || !strings.Contains(string(out), "abc") {
			t.Fatal(string(out), err)
		}
	}
	// A real settings change must retire both old tickets. The replacement
	// uses the new limits and can be prepared against the latest revision.
	cfg := v.Configuration
	cfg.Settings.TimeoutMS++
	if v.SourceCheck == "go-stateless-c0" {
		cfg.Settings.Mode = "pooled"
		cfg.Settings.AcceptSharedState = true
		cfg.Settings.Pool = &plugins.Pool{Instances: 1, Waiting: 1, IdleSeconds: 60, LifetimeSeconds: 300, Uses: 100}
	}
	pluginPath := "/api/v1/plugins/" + v.ID
	h, _ = a.expect(200, "GET", pluginPath, nil)
	if code, _, out := a.do("PUT", pluginPath, cfg, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
		t.Fatal(code, out)
	}
	awaitRevision()
	for ticket := range receipts {
		if m.Lookup(ticket) != nil {
			t.Fatal("old settings still callable")
		}
	}
	wait(2)
	snap, err = s.AuthorizedSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range snap.Publications.Active {
		if p.Settings.TimeoutMS != cfg.Settings.TimeoutMS || p.SettingsRevision != v.SettingsRevision+1 {
			t.Fatal("stale worker settings")
		}
	}
	if out, err := call(); err != nil || !strings.Contains(string(out), "abc") {
		t.Fatal(string(out), err)
	}
	// The two existing publications keep their slots even if a third mapping
	// sorts first. Only that new mapping waits for capacity.
	a.want("POST", "/api/v1/virtual-servers", map[string]any{
		"slug": "extra", "name": "Extra", "authRequired": false,
		"tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "extra_account"}},
	}, 201)
	for end := time.Now().Add(25 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st := workerclient.Report(s, m)
		if st.Ready == 2 && st.Pending == 1 && st.Reasons["capacity"] == 1 {
			g := map[string]float64{}
			workerclient.AppendTo(g, s, m)
			if g["composite_pending_capacity"] != 1 || g["composite_worker_up"] != 1 || g["composite_prepare_total"] != 5 {
				t.Fatal(g)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal(st)
		}
	}
	if out, err := call(); err != nil || !strings.Contains(string(out), "abc") {
		t.Fatal("existing publication lost its slot", string(out), err)
	}
	enable(false)
	wait(0)
	if out, err := call(); err == nil && strings.Contains(string(out), "abc") {
		t.Fatal("withdrawn publication still callable")
	}
}
