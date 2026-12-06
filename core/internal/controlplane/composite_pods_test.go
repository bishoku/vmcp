//go:build compositepods

package controlplane_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/embedded"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

// Only scripts/test-composite-pods.sh supplies this disposable database.
// Both gateways run the production binary in separate Kubernetes pods.
func TestCompositePods(t *testing.T) {
	if os.Getenv("VMCP_DISPOSABLE_POD_TEST") != "1" {
		t.Fatal("run scripts/test-composite-pods.sh against its disposable cluster")
	}
	// The normal control-plane TestMain restricts clients to loopback.
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "10.96.0.0/12")
	ctx := t.Context()
	// Never run the role changes against a developer-supplied database URL.
	a := setupDatabase(t, "postgres://postgres:pod-test@db:5432/vmcp?sslmode=disable", os.Getenv("VMCP_MASTER_KEY"))
	exec := func(sql string) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE ROLE lag LOGIN PASSWORD 'lag-test'")
	exec("GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO lag")
	exec("GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO lag")
	// The test role inherits access to the disposable schema, but can be
	// disconnected independently of the healthy gateway and control plane.
	ip := os.Getenv("POD_IP")
	ln, err := net.Listen("tcp", ip+":9090")
	if err != nil {
		t.Fatal(err)
	}
	blocked := &interruptedREST{started: make(chan struct{}, 2), stopped: make(chan struct{}, 2)}
	var hits atomic.Int64
	holding, resume := make(chan struct{}, 1), make(chan struct{})
	source := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Query().Get("id") == "hold" {
			select {
			case holding <- struct{}{}:
			case <-r.Context().Done():
				return
			}
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
		if blocked.serve(r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"account":"abc"}`))
	})}
	go source.Serve(ln)
	defer source.Close()
	str := map[string]string{"type": "string"}
	op := map[string]any{"name": "first", "method": "GET", "path": "/customer", "enabled": true, "readOnly": true,
		"parameters":     []any{map[string]any{"name": "id", "in": "query", "required": true, "schema": str}},
		"responseSchema": map[string]any{"type": "object", "properties": map[string]any{"account": str}}}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "source", "name": "Source", "kind": "rest", "url": "http://" + ln.Addr().String(), "rest": map[string]any{"allowInsecureHttp": true, "operations": []any{op}}}, 201)
	security := "/api/v1/upstreams/source/invocation-security"
	policy := func(allow bool) {
		current := a.want("GET", security, nil, 200)
		rules := map[string]any{}
		if !allow {
			rules["tools"] = map[string]any{"first": map[string]bool{"readOnly": false}}
		}
		a.want("PUT", security, map[string]any{"upstreamId": current["upstreamId"], "revision": current["revision"], "policy": rules}, 200)
	}
	policy(true)
	raw, err := os.ReadFile("/plugin.vmcp")
	if err != nil {
		t.Fatal(err)
	}
	v := upload(t, a, token, tenantUpload, raw, 201)
	cfg := v.Configuration
	cfg.Settings.TimeoutMS = 30000
	configure := func(enabled bool) {
		path := "/api/v1/plugins/" + v.ID
		h, _ := a.expect(200, "GET", path, nil)
		cfg.Enabled = enabled
		if code, _, out := a.do("PUT", path, cfg, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
			t.Fatal(code, out)
		}
	}
	configure(true)
	d := draft(v.ID)
	d.Tools = d.Tools[:1]
	a.want("POST", composites, d, 201)
	a.want("PATCH", "/api/v1/upstreams/summary", map[string]any{"enabled": true}, 200)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "public", "name": "Public", "authRequired": false, "tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "customer"}}}, 201)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "direct", "name": "Direct", "authRequired": false, "tools": []map[string]string{{"upstream": "source", "tool": "first", "alias": "customer"}}}, 201)
	t.Log("fixture ready")
	type status struct {
		snapshot.Status
		Composite embedded.Status `json:"composite"`
	}
	probe := func(node string) (status, bool) {
		var st status
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + node + ":8080/readyz")
		if err != nil {
			return st, false
		}
		defer resp.Body.Close()
		err = json.NewDecoder(resp.Body).Decode(&st)
		return st, err == nil
	}
	wait := func(node string, ok func(status) bool) status {
		t.Helper()
		var last status
		for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			st, valid := probe(node)
			if valid {
				last = st
				if ok(st) {
					return st
				}
			}
		}
		t.Fatalf("%s did not converge: %+v", node, last)
		return last
	}
	ready := func(st status) bool { return st.Ready && st.Composite.Ready == 1 }
	clients := map[string]*upstream.Client{}
	for _, node := range []string{"fast", "slow"} {
		wait(node, ready)
		c := upstream.NewClient("http://"+node+":8080/mcp/v1/virtual/public", nil, nil)
		if _, err := c.Initialize(ctx); err != nil {
			t.Fatal(node, err)
		}
		if c.SessionID() != "" {
			t.Fatal("pod isolation test requires stateless MCP")
		}
		defer c.Close(ctx)
		clients[node] = c
	}
	call := func(node string, want bool) {
		t.Helper()
		before := hits.Load()
		out, err := clients[node].CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`))
		if !want && hits.Load() != before {
			t.Fatal("denied request reached provider", node)
		}
		if (err == nil && strings.Contains(string(out), "abc")) != want {
			t.Fatal(node, string(out), err)
		}
	}
	disconnect := func() {
		exec("ALTER ROLE lag NOLOGIN")
		exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename='lag'")
	}
	reconnect := func() { exec("ALTER ROLE lag LOGIN") }
	// Keep a legacy GET open on the healthy pod. Recovery of the disconnected
	// pod changes its visible list without a configuration mutation.
	changed := watchToolList(t)
	changed()
	for _, revoke := range []bool{false, true} {
		call("fast", true)
		call("slow", true)
		done := make(chan error, 1)
		go func() {
			_, err := clients["slow"].CallTool(ctx, "customer", json.RawMessage(`{"id":"interrupt"}`))
			done <- err
		}()
		select {
		case <-blocked.started:
		case err := <-done:
			t.Fatal("call ended early", err)
		case <-time.After(5 * time.Second):
			t.Fatal("no REST step")
		}
		before := wait("slow", ready)
		cut := time.Now()
		disconnect()
		if revoke {
			configure(false)
			rev, err := store.Revision(ctx, a.pool)
			if err != nil {
				t.Fatal(err)
			}
			wait("fast", func(st status) bool { return st.Ready && st.Revision >= rev && st.Composite.Ready == 0 })
			call("fast", false)
		} else {
			call("fast", true)
		}
		select {
		case <-blocked.stopped:
			if elapsed := time.Since(cut); elapsed > before.MaxAge+time.Second {
				t.Fatal("late cancellation", elapsed)
			} else {
				t.Logf("provider saw cancellation %s after disconnect", elapsed)
			}
		case <-time.After(before.MaxAge + 2*time.Second):
			t.Fatal("stale gateway kept REST running")
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("stale result accepted")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call did not drain")
		}
		stale := wait("slow", func(st status) bool { return !st.Ready && st.Age >= st.MaxAge && st.Composite.Ready == 0 })
		t.Logf("revoked=%v slow revision=%d confirmation age at probe %s (limit %s)", revoke, stale.Revision, stale.Age, stale.MaxAge)
		call("slow", false)
		reconnect()
		if revoke {
			rev, err := store.Revision(ctx, a.pool)
			if err != nil {
				t.Fatal(err)
			}
			wait("slow", func(st status) bool { return st.Ready && st.Revision >= rev && st.Composite.Ready == 0 })
			call("slow", false)
			configure(true)
		}
		wait("fast", ready)
		recovered := wait("slow", ready)
		if !revoke {
			if recovered.Revision != before.Revision {
				t.Fatal("expected unchanged revision")
			}
			changed()
			t.Log("fast SSE observed slow recovery at unchanged revision", recovered.Revision)
		}
		call("fast", true)
		call("slow", true)
	}
	// A newer revision is visible but this gateway cannot load the new
	// snapshot. Composite work must stop before the normal freshness deadline.
	started := make(chan error, 1)
	go func() {
		_, err := clients["slow"].CallTool(ctx, "customer", json.RawMessage(`{"id":"interrupt"}`))
		started <- err
	}()
	select {
	case <-blocked.started:
	case <-time.After(5 * time.Second):
		t.Fatal("missing step before failed reload")
	}
	exec("REVOKE SELECT ON upstreams FROM lag")
	policy(false)
	gap := wait("slow", func(st status) bool {
		return st.ObservedRevision > st.Revision && st.Composite.Ready == 0 && strings.Contains(st.Reason, "refresh failed")
	})
	if !gap.Ready || gap.Age >= gap.MaxAge {
		t.Fatal("failed reload was only detected at expiry", gap)
	}
	select {
	case <-blocked.stopped:
	case <-time.After(time.Second):
		t.Fatal("failed reload did not interrupt REST")
	}
	select {
	case err := <-started:
		if err == nil {
			t.Fatal("revoked result returned")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("revoked call did not drain")
	}
	call("slow", false)
	t.Logf("reload failed at revision %d, observed %d, age %s", gap.Revision, gap.ObservedRevision, gap.Age)
	exec("GRANT SELECT ON upstreams TO lag")
	wait("slow", func(st status) bool {
		return st.Ready && st.Revision >= gap.ObservedRevision && st.Composite.Ready == 0
	})
	call("slow", false)
	wait("fast", func(st status) bool { return st.Revision >= gap.ObservedRevision && st.Composite.Ready == 0 })
	call("fast", false)
	policy(true)
	// Restoring a provider policy requires explicit review of the binding.
	path := composites + "/summary"
	h, _ := a.expect(200, "GET", path, nil)
	if code, _, out := a.do("PUT", path, d, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
		t.Fatal(code, out)
	}
	wait("fast", ready)
	call("fast", true)
	wait("slow", ready)
	call("slow", true)
	if blocked.attempts.Load() != 3 {
		t.Fatal("interrupted call replayed")
	}

	// Both paths share one provider, even across virtual servers. A quota
	// edit must propagate without replacing or re-publishing the plugin.
	setQuota := func(concurrent, rate int) {
		path := "/api/v1/upstreams/source/rest-quota"
		h, q := a.expect(200, "GET", path, nil)
		if code, _, out := a.do("PUT", path, map[string]any{"upstreamId": q["upstreamId"], "concurrent": concurrent, "perMinute": rate}, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
			t.Fatal(code, out)
		}
		rev, err := store.Revision(ctx, a.pool)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range []string{"fast", "slow"} {
			wait(node, func(st status) bool { return ready(st) && st.Revision >= rev })
		}
	}
	direct := upstream.NewClient("http://fast:8080/mcp/v1/virtual/direct", nil, nil)
	if _, err := direct.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	defer direct.Close(ctx)
	denied := func(c *upstream.Client) {
		t.Helper()
		before := hits.Load()
		_, err := c.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`))
		if err == nil || !strings.Contains(err.Error(), "429") || hits.Load() != before {
			t.Fatal("expected quota rejection before provider", err)
		}
	}
	setQuota(1, 0)
	for _, pair := range [][2]*upstream.Client{{direct, clients["fast"]}, {clients["fast"], direct}} {
		done := make(chan error, 1)
		go func() { _, err := pair[0].CallTool(ctx, "customer", json.RawMessage(`{"id":"hold"}`)); done <- err }()
		select {
		case <-holding:
		case err := <-done:
			t.Fatal("missing held call", err)
		case <-time.After(5 * time.Second):
			t.Fatal("no provider call")
		}
		denied(pair[1])
		call("slow", true) // concurrency is local to the gateway
		select {
		case resume <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("held request lost")
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	setQuota(0, 2)
	if _, err := direct.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`)); err != nil {
		t.Fatal(err)
	}
	call("slow", true)
	denied(direct)
	denied(clients["fast"])
	denied(clients["slow"])
	setQuota(0, 0)
	call("slow", true)
	t.Log("direct and composite calls shared the pod slot in both directions and consumed exactly two shared Redis tokens across pods")

	// Coordinate with the disposable cluster runner. Never retry an ambiguous
	// operation after the provider has already received it.
	before := hits.Load()
	lost := make(chan error, 1)
	go func() {
		_, err := clients["fast"].CallTool(ctx, "customer", json.RawMessage(`{"id":"hold"}`))
		lost <- err
	}()
	select {
	case <-holding:
	case <-time.After(5 * time.Second):
		t.Fatal("provider never received interrupted call")
	}
	t.Log("replace fast pod now")
	select {
	case err := <-lost:
		if err == nil {
			t.Fatal("interrupted call succeeded")
		}
	case <-time.After(22 * time.Second):
		t.Fatal("pod loss did not interrupt the call")
	}
	call("slow", true)
	if hits.Load() != before+2 {
		t.Fatal("unexpected provider replay")
	}
	if err := os.WriteFile("/survived", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(45 * time.Second); ; {
		if _, err := os.Stat("/replaced"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replacement pod was not created")
		}
		time.Sleep(100 * time.Millisecond)
	}
	wait("fast", ready)
	call("fast", true)
	if hits.Load() != before+3 {
		t.Fatal("unexpected provider replay after replacement")
	}
	t.Log("surviving and replacement gateways served fresh calls without replay")
}

func watchToolList(t *testing.T) func() {
	t.Helper()
	const url = "http://fast:8080/mcp/v1/virtual/public"
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	t.Cleanup(cancel)
	session := ""
	send := func(method, body string) *http.Response {
		req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		if method == "GET" {
			req.Header.Set("Accept", "text/event-stream")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode/100 != 2 {
			resp.Body.Close()
			t.Fatal(method, resp.Status)
		}
		return resp
	}
	init := send("POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"watch","version":"1"}}}`)
	session = init.Header.Get("Mcp-Session-Id")
	init.Body.Close()
	if session == "" {
		t.Fatal("missing legacy session")
	}
	send("POST", `{"jsonrpc":"2.0","method":"notifications/initialized"}`).Body.Close()
	stream := send("GET", "")
	t.Cleanup(func() { stream.Body.Close() })
	lines := bufio.NewScanner(stream.Body)
	return func() {
		t.Helper()
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), "data: ") && strings.Contains(lines.Text(), "notifications/tools/list_changed") {
				return
			}
		}
		t.Fatal("missing tools/list_changed", lines.Err())
	}
}
