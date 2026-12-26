package health

import (
	"bytes"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPeriodicChecksPreserveHealthAndSuppressTraces(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	t.Setenv("VMCP_MCP_20260728", "1")
	ctx := t.Context()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("traceparent") != "" {
			t.Error("propagated health trace")
		}
		http.Error(w, "private-body", 503)
	}))
	defer srv.Close()
	var id string
	if err = pool.QueryRow(ctx, `INSERT INTO upstreams(tenant_id,slug,name,url,transport) SELECT id,'broken','Broken','https://example.com','streamable_http' FROM tenants LIMIT 1 RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	c := Checker{Pool: pool, Node: "test", Snap: restSnapshot{&config.Snapshot{Upstreams: map[string]config.Upstream{id: {ID: id, Slug: "broken", Transport: "streamable_http", URL: srv.URL}}}}, Log: slog.New(slog.NewJSONHandler(&buf, nil)), Breakers: resilience.NewRegistry(1, 0)}
	rec := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer func() { otel.SetTracerProvider(old); _ = provider.Shutdown(ctx) }()
	parent, span := provider.Tracer("test").Start(ctx, "parent")
	defer span.End()
	c.CheckOnce(parent)
	if len(rec.Ended()) != 0 || !span.IsRecording() {
		t.Fatal("health trace leaked or caller ended")
	}
	var state string
	if err := pool.QueryRow(ctx, "SELECT state FROM upstream_health WHERE node='test'").Scan(&state); err != nil || state != "unhealthy" {
		t.Fatal(state, err)
	}
	for _, key := range []string{`"upstream":"broken"`, `"reason":`, `"duration_ms":`} {
		if !strings.Contains(buf.String(), key) {
			t.Fatal(buf.String())
		}
	}
	if strings.Contains(buf.String(), "private-body") {
		t.Fatal("response leaked in log")
	}
}
