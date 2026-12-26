package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/telemetry"
)

func TestMetricsUseConfiguredAliasesAndOriginalUpstreamTool(t *testing.T) {
	r := newRig(t)
	metrics := telemetry.New()
	r.handler.Metrics = metrics
	sid := r.initialize(t)
	r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "tables", Arguments: json.RawMessage(`{"secret":"do-not-export"}`)})
	vs := r.handler.Snap.Snapshot().VirtualServers["support"]
	vs.Blocked = map[string]string{"blocked": "policy deny"}
	r.handler.Snap.Snapshot().VirtualServers["support"] = vs
	r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "blocked"})
	// Arbitrary supplied tool/server names must never become label sets.
	r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "unconfigured-secret"})
	r.rpc(t, "unknown-secret", sid, mcp.MethodToolsList, nil)
	r.postgres.mu.Lock()
	r.postgres.failCall = true
	r.postgres.mu.Unlock()
	r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "tables"})
	out := httptest.NewRecorder()
	metrics.ServeHTTP(out, httptest.NewRequest("GET", "/metrics", nil))
	body := out.Body.String()
	for _, want := range []string{
		`vmcp_virtual_tool_calls_total{outcome="ok",tool="tables",virtual_server="support"} 1`,
		`vmcp_virtual_tool_calls_total{outcome="denied",tool="blocked",virtual_server="support"} 1`,
		`vmcp_virtual_tool_calls_total{outcome="error",tool="tables",virtual_server="support"} 1`,
		`vmcp_upstream_requests_total{method="tools/call",outcome="ok",tool="list_tables",upstream="postgres"} 1`,
		`vmcp_upstream_requests_total{method="tools/call",outcome="error",tool="list_tables",upstream="postgres"} 1`,
		`vmcp_virtual_requests_total{outcome="ok",virtual_server="support"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatal(want, body)
		}
	}
	if strings.Contains(body, "secret") || strings.Contains(body, "do-not-export") {
		t.Fatal("untrusted values became metric labels", body)
	}
}
func TestOperationOutcome(t *testing.T) {
	if operationOutcome(context.Background(), json.RawMessage(`{"isError":true}`), nil) != "tool_error" {
		t.Fatal("MCP tool error counted as success")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if operationOutcome(ctx, nil, errors.New("private error")) != "cancelled" {
		t.Fatal("cancellation outcome")
	}
}
func TestMetricsCountGatewayRetriesSeparately(t *testing.T) {
	for _, tc := range []struct {
		policy   string
		attempts int
	}{{"", 1}, {"never", 1}, {"once", 2}} {
		t.Run("policy="+tc.policy, func(t *testing.T) {
			recorder := recordToolSpans(t)
			r := newRig(t)
			metrics := telemetry.New()
			r.handler.Metrics = metrics
			failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
			defer failed.Close()
			snap := r.handler.Snap.Snapshot()
			up := snap.Upstreams["u-gh"]
			up.URL = failed.URL
			snap.Upstreams["u-gh"] = up
			vs := snap.VirtualServers["support"]
			vs.Tools[0].Tool.Annotations = json.RawMessage(`{"readOnlyHint":true,"idempotentHint":true}`)
			snap.InvocationSecurity.Upstreams = map[string]invocation.UpstreamPolicy{"u-gh": {Rule: invocation.Rule{Retry: tc.policy}}}
			snap.VirtualServers["support"] = vs
			sid := r.initialize(t)
			_, reply := r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "github__create_issue"})
			if reply.Error == nil {
				t.Fatal("failed upstream succeeded")
			}
			logical, retries := 0, 0
			for _, span := range recorder.Ended() {
				if span.Name() != "MCP: github / create_issue" {
					continue
				}
				logical++
				for _, event := range span.Events() {
					if event.Name == "retry scheduled" {
						retries++
					}
				}
			}
			if logical != 1 || retries != tc.attempts-1 {
				t.Fatalf("logical spans %d, retries %d", logical, retries)
			}
			out := httptest.NewRecorder()
			metrics.ServeHTTP(out, httptest.NewRequest("GET", "/metrics", nil))
			body := out.Body.String()
			for _, want := range []string{fmt.Sprintf(`vmcp_upstream_requests_total{method="tools/call",outcome="error",tool="create_issue",upstream="github"} %d`, tc.attempts), `vmcp_virtual_tool_calls_total{outcome="error",tool="github__create_issue",virtual_server="support"} 1`} {
				if !strings.Contains(body, want) {
					t.Fatal(want, body)
				}
			}
		})
	}
}
