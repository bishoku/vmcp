package virtual

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/telemetry"
)

func recordToolSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	old := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(old); _ = provider.Shutdown(t.Context()) })
	return recorder
}

func TestToolTraceRouting(t *testing.T) {
	recorder := recordToolSpans(t)
	r := newRig(t)
	mux := http.NewServeMux()
	r.handler.Register(mux)
	r.gw = httptest.NewServer(telemetry.New().Handler(mux))
	defer r.gw.Close()
	sid := r.initialize(t)
	const upstream = "MCP: postgres / list_tables"
	const virtual = "Virtual: support / tables"
	const dispatch = "MCP tools/call"
	const root = "POST /mcp/v1/virtual/{slug}"
	for _, fail := range []bool{false, true} {
		r.postgres.mu.Lock()
		r.postgres.failCall = fail
		r.postgres.mu.Unlock()
		recorder.Reset()
		resp, reply := r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "tables", Arguments: json.RawMessage(`{"secret":"do-not-export"}`)})
		if resp.StatusCode != 200 || (reply.Error != nil) != fail {
			t.Fatal("unexpected response")
		}
		byName := map[string]sdktrace.ReadOnlySpan{}
		for _, s := range recorder.Ended() {
			if strings.Contains(fmt.Sprint(s.Name(), s.Attributes(), s.Status(), s.Events()), "do-not-export") {
				t.Fatal("argument exposed")
			}
			byName[s.Name()] = s
		}
		for _, name := range []string{root, dispatch, virtual, upstream, "HTTP POST · tools/call"} {
			if byName[name] == nil {
				t.Fatalf("missing %s in %v", name, byName)
			}
		}
		for child, parent := range map[string]string{dispatch: root, virtual: dispatch, upstream: virtual, "HTTP POST · tools/call": upstream} {
			if byName[child].Parent().SpanID() != byName[parent].SpanContext().SpanID() {
				t.Fatalf("%s not under %s", child, parent)
			}
		}
		for _, name := range []string{dispatch, virtual, upstream} {
			if (byName[name].Status().Code == codes.Error) != fail {
				t.Fatalf("span %s status %v", name, byName[name].Status())
			}
		}
	}
	recorder.Reset()
	r.rpc(t, "support", sid, mcp.MethodToolsCall, mcp.CallToolParams{Name: "arbitrary-private-name"})
	for _, s := range recorder.Ended() {
		if strings.Contains(fmt.Sprint(s.Name(), s.Attributes(), s.Events(), s.Status()), "arbitrary-private-name") || s.Name() == upstream {
			t.Fatal("unconfigured tool appeared in trace")
		}
	}
}

func TestToolTraceDecisions(t *testing.T) {
	rec := recordToolSpans(t)
	for _, tc := range []struct {
		err            error
		outcome, event string
		failed         bool
	}{
		{errCircuitOpen, "error", "circuit breaker open", true},
		{errAuthorizationChanged, "denied", "invocation denied", false},
		{nil, "tool_error", "", true},
	} {
		_, s := otel.Tracer("test").Start(t.Context(), "operation")
		endUpstream(s, tc.outcome, tc.err)
		got := rec.Ended()[0]
		if (got.Status().Code == codes.Error) != tc.failed {
			t.Fatal(got.Status())
		}
		if tc.event != "" && (len(got.Events()) != 1 || got.Events()[0].Name != tc.event) {
			t.Fatal(got.Events())
		}
		rec.Reset()
	}
}
