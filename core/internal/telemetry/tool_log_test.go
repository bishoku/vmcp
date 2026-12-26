package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToolCompletionLog(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	c := ToolCompletion{Server: "vs-042", Alias: "lookup4", Kind: "rest", Upstream: "up-46", Operation: "op4", Outcome: "ok"}
	c.log(t.Context(), slog.LevelInfo, "mcp", 200, 751)
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil || record["msg"] != "tools/call · vs-042 / lookup4 → REST up-46 / op4 · ok · HTTP 200 · 751 ms" || record["operation"] != "op4" || record["duration_ms"] != float64(751) {
		t.Fatal(buf.String())
	}
	c.Kind, c.Outcome, c.Reason = "mcp", "tool_error", "tool_error"
	c.Operation = "op4\nforged"
	var detached context.Context
	h := New().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		detached = context.WithoutCancel(r.Context())
		c.Complete(r.Context())
		w.WriteHeader(200)
	}))
	buf.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp/v1/virtual/vs-042?secret=private", nil))
	c.Complete(detached)
	if !strings.Contains(buf.String(), "MCP up-46 / op4?forged · tool_error · HTTP 200") || strings.Contains(buf.String(), "private") || strings.Count(buf.String(), "\n") != 1 {
		t.Fatal(buf.String())
	}
}
