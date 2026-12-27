package virtual

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/fixture"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/omni"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

func TestPinnedRevisionMatrix(t *testing.T) {
	if os.Getenv("VMCP_REQUIRE_SDK_INTEROP") != "1" {
		t.Skip("requires pinned web SDKs")
	}
	t.Setenv("VMCP_MCP_20260728", "1")
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	for _, endpoint := range []string{"virtual", "omni"} {
		for _, in := range []string{"legacy", "modern"} {
			for _, out := range []string{"legacy", "modern"} {
				t.Run(endpoint+"/"+in+"/"+out, func(t *testing.T) {
					checkRevisionPair(t, endpoint, in, out)
				})
			}
		}
	}
}

func checkRevisionPair(t *testing.T, endpoint, in, out string) {

	rig := newRig(t)
	defer rig.handler.Sessions.Close()
	caps := mcp.ServerCapabilities{Tools: &mcp.ToolsCapability{}, Resources: &mcp.ResourcesCapability{}, Prompts: &mcp.ToolsCapability{}}
	var reads, prompts atomic.Int64
	var requests, calls, opened, peak, arrived atomic.Int64
	var active sync.Map
	var activeCount atomic.Int64
	barrier := make(chan struct{})
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "DELETE" {
			if _, ok := active.LoadAndDelete(r.Header.Get("Mcp-Session-Id")); !ok {
				t.Error("closing unknown upstream session")
			} else {
				activeCount.Add(-1)
			}
			w.WriteHeader(204)
			return
		}
		var msg mcp.Message
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
			return
		}
		if out == "legacy" && r.Header.Get("MCP-Protocol-Version") == mcp.ProtocolVersion20260728 {
			http.Error(w, "unsupported version", 400)
			return
		}
		var result any
		if out == "modern" {
			if r.Header.Get("Mcp-Method") != msg.Method || r.Header.Get("MCP-Protocol-Version") != mcp.ProtocolVersion20260728 || r.Header.Get("Mcp-Session-Id") != "" {
				t.Errorf("unexpected modern headers on %s", msg.Method)
				http.Error(w, "headers", 400)
				return
			}
		}
		switch msg.Method {
		case mcp.MethodDiscover:
			result = mcp.DiscoverServer("fixture", "", caps)
		case mcp.MethodInitialize:
			if out != "legacy" {
				t.Error("modern handshake")
			}
			sid := fmt.Sprintf("fixture-%d", opened.Add(1))
			active.Store(sid, true)
			n := activeCount.Add(1)
			for prev := peak.Load(); prev < n && !peak.CompareAndSwap(prev, n); prev = peak.Load() {
			}
			w.Header().Set("Mcp-Session-Id", sid)
			result = mcp.InitializeResult{ProtocolVersion: mcp.ProtocolVersion20250618, ServerInfo: mcp.Implementation{Name: "fixture", Version: "1"}, Capabilities: caps}
		case mcp.MethodInitialized:
			w.WriteHeader(202)
			return
		case "resources/read", "prompts/get":
			var p struct{ URI, Name string }
			if err := json.Unmarshal(msg.Params, &p); err != nil {
				t.Error(err)
			}
			_, live := active.Load(r.Header.Get("Mcp-Session-Id"))
			if out == "legacy" && !live {
				t.Error("catalog request without legacy session")
			}
			if msg.Method == "resources/read" {
				reads.Add(1)
				if p.URI != "doc://physical" || (out == "modern" && r.Header.Get("Mcp-Name") != p.URI) {
					t.Error("incorrect resource routing")
				}
				result = map[string]any{"contents": []map[string]string{{"uri": p.URI, "text": "remote guide"}}}
			} else {
				prompts.Add(1)
				if p.Name != "physical" || (out == "modern" && r.Header.Get("Mcp-Name") != p.Name) {
					t.Error("incorrect prompt routing")
				}
				result = map[string]any{"messages": []any{map[string]any{"role": "user", "content": map[string]string{"type": "text", "text": "remote review"}}}}
			}
		case mcp.MethodToolsCall:
			var p mcp.CallToolParams
			_ = json.Unmarshal(msg.Params, &p)
			_, live := active.Load(r.Header.Get("Mcp-Session-Id"))
			if p.Name != "list_tables" || (out == "modern" && r.Header.Get("Mcp-Name") != p.Name) || (out == "legacy" && !live) {
				t.Error("incorrect upstream call")
			}
			if strings.Contains(string(p.Arguments), "burst") {
				if arrived.Add(1) == 4 {
					close(barrier)
				}
				select {
				case <-barrier:
				case <-time.After(5 * time.Second):
					t.Error("parallel calls stalled")
				}
			}
			calls.Add(1)
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": p.Name}}}
		default:
			t.Errorf("unexpected %s", msg.Method)
			http.Error(w, "unexpected", 400)
			return
		}
		reply, _ := mcp.NewResult(msg.ID, result)
		if out == "modern" {
			mcp.CompleteResult(msg.Method, reply)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer fixture.Close()
	h := rig.handler
	snap := h.Snap.Snapshot()
	up := snap.Upstreams["u-pg"]
	up.URL = fixture.URL
	snap.Upstreams["u-pg"] = up
	v := snap.VirtualServers["support"]
	v.OmniEnabled = true
	if endpoint == "virtual" {
		v.Guidance = config.Guidance{
			Resources: []config.LocalResource{{Enabled: true, Name: "guide", MimeType: "text/plain", Text: "local guide"}},
			Prompts:   []config.LocalPrompt{{Enabled: true, Name: "hello", Arguments: []config.PromptArgument{{Name: "who", Required: true}}, Messages: []config.PromptMessage{{Role: "user", Text: "Hello {{arg:who}}"}}}},
		}
		v.Catalog = []config.VirtualCatalogObject{
			{Kind: "resource", UpstreamID: "u-pg", Original: "doc://physical", Exposed: "vmcp://postgres/alias/guide", Definition: mcp.CatalogObject{}.With("name", "guide").With("uri", "vmcp://postgres/alias/guide")},
			{Kind: "prompt", UpstreamID: "u-pg", Original: "physical", Exposed: "review", Definition: mcp.CatalogObject{}.With("name", "review")},
		}
		v = v.WithGuidance(snap.Upstreams).WithPreparedMetadata()
	}
	snap.VirtualServers["support"] = v
	snap.AgentKeys = map[string]config.AgentKey{string(store.HashKey("runtime-key")): {ID: "matrix", Slug: "agent", Servers: map[string]bool{"support": true}}}
	mux := http.NewServeMux()
	h.Register(mux)
	gateway := httptest.NewServer(mux)
	defer gateway.Close()
	url := gateway.URL + "/mcp/v1/virtual/support"
	if endpoint == "omni" {
		secret := strings.Repeat("s", 32)
		mux := http.NewServeMux()
		h.RegisterOmni(mux, secret)
		dp := httptest.NewServer(mux)
		defer dp.Close()
		backend, _ := omni.NewBackend(dp.URL, secret)
		index := omni.NewIndex(nil)
		index.Refresh(context.Background(), backend)
		server := httptest.NewServer((&omni.Server{Backend: backend, Index: index}).Handler())
		defer server.Close()
		url = server.URL + "/mcp/v1/omni"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "node", "../../../web/scripts/mcp-revision-matrix.mjs", url, in, endpoint).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if endpoint == "virtual" && (reads.Load() != 1 || prompts.Load() != 1) {
		t.Fatalf("unexpected upstream reads=%d prompts=%d", reads.Load(), prompts.Load())
	}
	if calls.Load() != 25 {
		t.Fatalf("upstream calls %d", calls.Load())
	}
	wantPeak := int64(0)
	if out == "legacy" {
		wantPeak = 4
		if endpoint == "virtual" && in == "legacy" {
			wantPeak = 1
		}
	}
	if peak.Load() != wantPeak {
		t.Fatalf("peak sessions %d, want %d", peak.Load(), wantPeak)
	}
	if endpoint == "omni" || in == "modern" {
		if h.Sessions.Len() != 0 {
			t.Fatal("registered a transient call as a long-lived session")
		}
		awaitEnd := time.Now().Add(time.Second)
		for activeCount.Load() != 0 && time.Now().Before(awaitEnd) {
			time.Sleep(time.Millisecond)
		}
		if activeCount.Load() != 0 {
			t.Fatal("upstream sessions leaked")
		}
	}
	t.Logf("%s upstream HTTP requests=%d peak sessions=%d", output, requests.Load(), peak.Load())
}

func TestModernPrimaryLegacyFallback(t *testing.T) {
	t.Setenv("VMCP_MCP_20260728", "1")
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	var available atomic.Bool
	available.Store(true)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			http.Error(w, "unavailable", 503)
			return
		}
		var m mcp.Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		result := any(mcp.DiscoverServer("primary", "", mcp.ServerCapabilities{Tools: &mcp.ToolsCapability{}}))
		switch m.Method {
		case mcp.MethodDiscover:
		case mcp.MethodToolsCall:
			result = map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": "primary"}}}
		default:
			t.Errorf("unexpected %s", m.Method)
		}
		reply, _ := mcp.NewResult(m.ID, result)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer primary.Close()
	legacy := httptest.NewServer(fixture.New(fixture.Options{}))
	defer legacy.Close()
	up := config.Upstream{URL: primary.URL, FallbackURLs: []string{legacy.URL}}
	preferences := new(upstream.PreferenceCache)
	call := func(up config.Upstream, want string) {
		c, err := dial(context.Background(), up, preferences, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(context.Background())
		result, err := c.CallTool(context.Background(), "echo", json.RawMessage(`{"message":"fallback"}`))
		if err != nil || !strings.Contains(string(result), want) {
			t.Fatalf("result %s, err %v", result, err)
		}
	}
	call(up, "primary")
	// A warm dispatch may already have executed. Fail it once, then let a
	// separate invocation discover the failed primary and use the fallback.
	available.Store(false)
	c, err := dial(context.Background(), up, preferences, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.CallTool(context.Background(), "echo", json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected an ambiguous failure")
	}
	_ = c.Close(context.Background())
	call(up, "fallback")
}

func TestModernCancellationClosesLegacySession(t *testing.T) {
	for _, method := range []string{mcp.MethodToolsCall, "resources/read"} {
		t.Run(method, func(t *testing.T) { checkModernCancellation(t, method) })
	}
}

func checkModernCancellation(t *testing.T, method string) {
	t.Setenv("VMCP_MCP_20260728", "1")
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	started := make(chan struct{})
	closed := make(chan struct{})
	legacy := fixture.New(fixture.Options{})
	physical := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			legacy.ServeHTTP(w, r)
			close(closed)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if msg, err := mcp.Decode(raw); err == nil && msg.Method == method {
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("lost upstream cancellation")
			}
			return
		}
		legacy.ServeHTTP(w, r)
	}))
	defer physical.Close()
	rig := newRig(t)
	snap := rig.handler.Snap.Snapshot()
	vs := snap.VirtualServers["support"]
	vs.Catalog = []config.VirtualCatalogObject{{Kind: "resource", Original: "doc://guide", Exposed: "vmcp://postgres/alias/guide", UpstreamID: "u-pg"}}
	snap.VirtualServers["support"] = vs
	up := snap.Upstreams["u-pg"]
	up.URL = physical.URL
	snap.Upstreams["u-pg"] = up
	mux := http.NewServeMux()
	rig.handler.Register(mux)
	gw := httptest.NewServer(mux)
	defer gw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := upstream.NewClient(gw.URL+"/mcp/v1/virtual/support", nil, nil)
	if _, err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"name": "tables", "arguments": map[string]any{}}
	if method == "resources/read" {
		params = map[string]any{"uri": "vmcp://postgres/alias/guide"}
	}
	done := make(chan error, 1)
	go func() {
		_, err := client.Call(ctx, method, params)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("dispatch timed out")
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected cancellation")
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("legacy cleanup timed out")
	}
}

func TestModernTemplateOnlyServer(t *testing.T) {
	t.Setenv("VMCP_MCP_20260728", "1")
	rig := newRig(t)
	defer rig.handler.Sessions.Close()
	snap := rig.handler.Snap.Snapshot()
	vs := snap.VirtualServers["support"]
	vs.Catalog = []config.VirtualCatalogObject{{Kind: "template", Original: "doc://items/{id}", Exposed: "vmcp://postgres/template/doc://items/{id}", UpstreamID: "u-pg", Subscribe: true, Complete: true}}
	snap.VirtualServers["support"] = vs.WithPreparedMetadata()
	client := upstream.NewClient(rig.gw.URL+"/mcp/v1/virtual/support", nil, nil)
	info, err := client.Initialize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.ProtocolVersion != mcp.ProtocolVersion20260728 || info.Capabilities.Resources != nil || info.Capabilities.Completions != nil {
		t.Fatalf("unexpected capabilities: %+v", info)
	}
	for _, method := range []string{"resources/list", "resources/templates/list", "completion/complete", "resources/subscribe"} {
		if _, err := client.Call(t.Context(), method, map[string]string{}); err == nil {
			t.Fatalf("%s accepted", method)
		}
	}
	if _, err := client.Call(t.Context(), "resources/read", map[string]string{"uri": "vmcp://postgres/template/doc://items/42"}); err == nil {
		t.Fatal("template expanded")
	}
	if rig.handler.Sessions.Len() != 0 {
		t.Fatal("modern methods persisted a session")
	}
}

func TestModernCatalogPagesAcrossReplicas(t *testing.T) {
	t.Setenv("VMCP_MCP_20260728", "1")
	vs := config.VirtualServer{Slug: "support"}
	for i := 0; i < listPageSize; i++ {
		name := fmt.Sprintf("remote_%d", i)
		vs.Catalog = append(vs.Catalog, config.VirtualCatalogObject{Kind: "prompt", Exposed: name, Original: name, UpstreamID: "u-pg", Definition: mcp.CatalogObject{}.With("name", name)})
	}
	vs.Guidance = config.Guidance{Prompts: []config.LocalPrompt{{Name: "local", Enabled: true, Messages: []config.PromptMessage{{Role: "user", Text: "Hi"}}}}}
	replica := func(revision int64) *upstream.Client {
		rig := newRig(t)
		t.Cleanup(rig.handler.Sessions.Close)
		snap := rig.handler.Snap.Snapshot()
		snap.Revision = revision
		snap.VirtualServers["support"] = vs.WithGuidance(snap.Upstreams).WithPreparedMetadata()
		client := upstream.NewClient(rig.gw.URL+"/mcp/v1/virtual/support", nil, nil)
		if _, err := client.Initialize(t.Context()); err != nil {
			t.Fatal(err)
		}
		return client
	}
	first, second := replica(1), replica(1)
	raw, err := first.Call(t.Context(), "prompts/list", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Prompts                            []mcp.CatalogObject
		NextCursor, CacheScope, ResultType string
		TTL                                *int `json:"ttlMs"`
	}
	if json.Unmarshal(raw, &page) != nil || len(page.Prompts) != listPageSize || page.NextCursor == "" || page.CacheScope != "private" || page.TTL == nil || *page.TTL != 0 || page.ResultType != "complete" {
		t.Fatalf("invalid first page: %s", raw)
	}
	params := map[string]string{"cursor": page.NextCursor}
	raw, err = second.Call(t.Context(), "prompts/list", params)
	if err != nil || !strings.Contains(string(raw), "vmcp_local__local") || strings.Contains(string(raw), "nextCursor") {
		t.Fatalf("invalid second page: %s %v", raw, err)
	}
	if _, err := replica(2).Call(t.Context(), "prompts/list", params); err == nil {
		t.Fatal("stale cursor accepted")
	}
}
