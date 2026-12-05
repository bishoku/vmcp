package controlplane_test

import (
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
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
)

// Go caches the process root pool. Use a fresh Linux process so a previous
// test cannot populate it before the private CA bundle is installed.
func TestEmbeddedCompositeSystemRoots(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getenv("VMCP_TEST_RESET_PLUGIN") == "" || os.Getenv("VMCP_TEST_DATABASE_URL") == "" {
		t.Skip("requires Linux, a CLI package and PostgreSQL")
	}
	if os.Getenv("VMCP_TEST_ROOT_CHILD") == "1" {
		exerciseComposite(t, true)
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestEmbeddedCompositeSystemRoots$", "-test.v")
	cmd.Env = append(os.Environ(), "VMCP_TEST_ROOT_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("private system CA: %v\n%s", err, out)
	}
}

func TestEmbeddedComposite(t *testing.T) { exerciseComposite(t, false) }
func exerciseComposite(t *testing.T, systemRoots bool) {
	failures := &interruptedREST{started: make(chan struct{}, 1), stopped: make(chan struct{}, 1)}
	path := os.Getenv("VMCP_TEST_RESET_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_RESET_PLUGIN to the two-tool CLI package")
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
		if failures.serve(r) {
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
	cfg := v.Configuration
	cfg.Settings.TimeoutMS = 20000
	if v.SourceCheck != contract.StatelessProfile {
		t.Fatal("missing checked source profile")
	}
	cfg.Settings.Mode = "pooled"
	cfg.Settings.AcceptSharedState = true
	cfg.Settings.Pool = &plugins.Pool{Instances: 1, Waiting: 1, IdleSeconds: 60, LifetimeSeconds: 300, Uses: 100}
	if code, _, out := a.do("PUT", "/api/v1/plugins/"+v.ID, cfg, map[string]string{"If-Match": `"1"`}); code != 200 {
		t.Fatal(code, out)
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
	s := &snapshot.Syncer{Pool: a.pool, Box: a.control.Store.Box, Log: slog.Default(), PollInterval: 100 * time.Millisecond}
	// Add a valid WASM custom section so both the package and compiled-code
	// keys change. Keep the tool ABI and REST contracts identical.
	var pkg contract.Package
	if err := contract.Decode(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	pkg.Manifest.Version = "9.8.7"
	pkg.WASM = append(pkg.WASM, 0, 4, 2, 'v', '2', 1)
	nextRaw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	next := upload(t, a, token, tenantUpload, nextRaw, 201)
	// A valid reset signature passes static upload checks. A nonzero result
	// must still prevent publication when the gateway probes the module.
	pkg.Manifest.Version = "9.8.8"
	pkg.WASM = reactor(1, "vmcp_tool_account", "vmcp_tool_overview")
	invalidRaw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	invalid := upload(t, a, token, tenantUpload, invalidRaw, 201)
	switchTo := func(id string) {
		path := composites + "/summary"
		h, _ := a.expect(200, "GET", path, nil)
		d.PluginID = id
		if code, _, out := a.do("PUT", path, d, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
			t.Fatal(code, out)
		}
	}
	approve := func(version plugins.Version) {
		settings := version.Configuration
		settings.Settings = cfg.Settings
		if code, _, out := a.do("PUT", "/api/v1/plugins/"+version.ID, settings, map[string]string{"If-Match": `"1"`}); code != 200 {
			t.Fatal(code, out)
		}
	}
	approve(invalid)
	rollout := versionSwitch{original: v.ID, next: next.ID, invalid: invalid.ID, selectVersion: switchTo, approve: func() { approve(next) }}
	testEmbeddedGateway(t, a, s, failures, enable, rollout, func() int {
		cfg.Settings.TimeoutMS++
		path := "/api/v1/plugins/" + v.ID
		h, _ := a.expect(200, "GET", path, nil)
		if code, _, out := a.do("PUT", path, cfg, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
			t.Fatal(code, out)
		}
		return cfg.Settings.TimeoutMS
	})
}

func awaitEmbedded(t *testing.T, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("embedded state did not converge within", limit)
}

type interruptedREST struct {
	started, stopped chan struct{}
	attempts         atomic.Int32
}

func (b *interruptedREST) serve(r *http.Request) bool {
	if r.URL.Path != "/customer" || r.URL.Query().Get("id") != "interrupt" {
		return false
	}
	b.attempts.Add(1)
	select {
	case b.started <- struct{}{}:
	case <-r.Context().Done():
		return true
	}
	<-r.Context().Done()
	select {
	case b.stopped <- struct{}{}:
	default:
	}
	return true
}
