package wasmpool

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/telemetry"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	otlp "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// Use the application's actual provider and both of its readers. A shared
// plugin has one series even when several independent security pools exist.
func TestGatewayTelemetry(t *testing.T) {
	old := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(old) })
	exported := make(chan *otlp.ExportMetricsServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		msg := new(otlp.ExportMetricsServiceRequest)
		if err != nil || proto.Unmarshal(data, msg) != nil {
			t.Error("invalid OTLP payload")
			return
		}
		select {
		case exported <- msg:
		default:
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(server.Close)
	t.Setenv("VMCP_OTEL_ENABLED", "")
	t.Setenv("OTEL_SDK_DISABLED", "false")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	t.Setenv("OTEL_LOGS_EXPORTER", "none")
	t.Setenv("OTEL_METRICS_EXPORTER", "otlp")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", server.URL+"/v1/metrics")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_PROTOCOL", "http/protobuf")
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "600000")
	sdk, err := telemetry.Start(t.Context(), "data-plane", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sdk.Close)
	b := budget(t, 12*page)
	c := config()
	c.IdleTimeout = time.Minute
	p := start(t, c, b)
	q := start(t, c, b)
	for _, pool := range []*Pool{p, q} {
		if err := pool.Run(t.Context(), noop); err != nil {
			t.Fatal(err)
		}
	}
	scrape := func() string {
		rec := httptest.NewRecorder()
		sdk.Metrics.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	b.RecordPreparation(t.Context(), time.Second, nil)
	b.RecordInvocation(t.Context(), time.Second, 500*time.Millisecond, context.Canceled)
	text := scrape()
	for _, want := range []string{
		"vmcp_wasm_reserved_bytes 524288",
		`vmcp_wasm_plugin_idle{plugin_id="sample",plugin_version="1"} 2`,
		`vmcp_wasm_plugin_linear_bytes{plugin_id="sample",plugin_version="1"} 131072`,
		`vmcp_wasm_plugin_largest_bytes{plugin_id="sample",plugin_version="1"} 65536`,
		"vmcp_wasm_checkout_seconds_count 2",
		`vmcp_wasm_prepare_seconds_count{outcome="success"} 1`,
		`vmcp_wasm_invoke_seconds_sum{outcome="error"} 1`,
		`vmcp_wasm_rest_wait_seconds_sum{outcome="error"} 0.5`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in %s", want, text)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := otel.GetMeterProvider().(*sdkmetric.MeterProvider).ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	found, waitFound := false, false
	select {
	case msg := <-exported:
		for _, resource := range msg.ResourceMetrics {
			for _, scope := range resource.ScopeMetrics {
				for _, m := range scope.Metrics {
					if m.Name == "vmcp_wasm_rest_wait_seconds" {
						pts := m.GetHistogram().GetDataPoints()
						waitFound = m.Unit == "s" && len(pts) == 1 && pts[0].GetCount() == 1 && pts[0].GetSum() == 0.5
					}
					if m.Name == "vmcp_wasm_plugin_idle" {
						pts := m.GetGauge().DataPoints
						found = len(pts) == 1 && pts[0].GetAsInt() == 2 && len(pts[0].Attributes) == 2
					}
				}
			}
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !waitFound {
		t.Fatal("missing OTLP REST wait histogram")
	}
	if !found {
		t.Fatal("missing aggregated OTLP gauge")
	}
	p.Retire()
	if !strings.Contains(scrape(), `vmcp_wasm_plugin_draining_pools{plugin_id="sample",plugin_version="1"} 1`) {
		t.Fatal("missing draining pool")
	}
	p.Close()
	if !strings.Contains(scrape(), `vmcp_wasm_plugin_events_total{event="created",plugin_id="sample",plugin_version="1"} 2`) {
		t.Fatal("counter decreased when a sibling pool closed")
	}
	q.Close()
	if strings.Contains(scrape(), `plugin_id="sample"`) {
		t.Fatal("stale plugin labels")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scrape(), "vmcp_wasm_budget_bytes ") {
		t.Fatal("budget callback still registered")
	}
}
