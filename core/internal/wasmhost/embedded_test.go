package wasmhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestEmbeddedSDKReuse(t *testing.T) {
	path := os.Getenv("VMCP_TEST_RESET_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_RESET_PLUGIN to the checked two-tool SDK template with vmcp_reset")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	old := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() { otel.SetMeterProvider(old); _ = provider.Shutdown(context.Background()) })
	const limit = 64 << 20
	b, err := wasmpool.NewBudget(limit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	cfg := wasmpool.Config{
		InstanceBytes: limit, RetainBytes: limit, MaxUses: 100,
		IdleTimeout: time.Minute, Lifetime: time.Minute, InitTimeout: time.Second, ResetTimeout: time.Second,
	}
	var lib Library
	limits := Limits{Calls: 4, Bytes: 1 << 20, Timeout: 5 * time.Second}
	digest := digestOf(raw)
	e, err := lib.Prepare(t.Context(), "example", digest, "account", func(context.Context) ([]byte, error) { return raw, nil }, limits, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil || b.Reserved() != 0 {
			t.Fatal(err, b.Reserved())
		}
	})
	other, err := lib.Prepare(t.Context(), "other", digest, "overview", func(context.Context) ([]byte, error) { t.Fatal("duplicate artifact read"); return nil, nil }, limits, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	if n, k := lib.Counts(); n != 1 || k != 1 || other.pool == e.pool {
		t.Fatal("expected shared code, independent pools")
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	// Different package bytes may share code, but never inherit another
	// manifest's validated exports. Both checks run outside invocation.
	load := func(raw []byte) func(context.Context) ([]byte, error) {
		return func(context.Context) ([]byte, error) { return raw, nil }
	}
	alternate := append([]byte(" "), raw...)
	sibling, err := lib.Prepare(t.Context(), "alternate", digestOf(alternate), "overview", load(alternate), limits, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	if n, k := lib.Counts(); n != 1 || k != 2 {
		t.Fatal(n, k)
	}
	if err := sibling.Close(); err != nil {
		t.Fatal(err)
	}
	invalid := bytes.Replace(raw, []byte(`"overview"`), []byte(`"not_exported"`), 1)
	if bytes.Equal(invalid, raw) {
		t.Fatal("missing overview in fixture")
	}
	if bad, err := lib.Prepare(t.Context(), "bad", digestOf(invalid), "account", load(invalid), limits, cfg, b); err == nil {
		bad.Close()
		t.Fatal("accepted mismatched manifest on code hit")
	}
	if bad, err := lib.Prepare(t.Context(), "bad", "wrong", "account", load(raw), limits, cfg, b); !errors.Is(err, composite.ErrRejected) {
		if bad != nil {
			bad.Close()
		}
		t.Fatal("missing digest fence", err)
	}
	if n, k := lib.Counts(); n != 1 || k != 1 {
		t.Fatal(n, k)
	}
	for _, tc := range []struct{ tool, id string }{{"account", "alice"}, {"overview", "bob"}, {"account", "carol"}} {
		tool, customerID := tc.tool, tc.id
		input, _ := json.Marshal(map[string]string{"id": customerID})
		customer, _ := json.Marshal(map[string]string{"account": customerID})
		out, err := e.Invoke(t.Context(), tool, input, func(_ context.Context, calls []composite.Call) ([]json.RawMessage, error) {
			values := map[string]json.RawMessage{"customer": customer, "orders": []byte("2"), "payments": []byte("0")}
			var result []json.RawMessage
			for _, c := range calls {
				result = append(result, values[c.Name])
			}
			return result, nil
		})
		if err != nil || (tool == "account" && string(out) != string(customer)) {
			t.Fatal(tool, string(out), err)
		}
	}
	if s := e.Stats(); s.Created != 1 || s.Reused != 2 || s.Idle != 1 || s.ResetFailures != 0 || s.IdleBytes == 0 {
		t.Fatal(s)
	}
	if _, err := e.Invoke(t.Context(), "missing", nil, nil); !errors.Is(err, composite.ErrRejected) {
		t.Fatal(err)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	points := map[string]metricdata.HistogramDataPoint[float64]{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			hist, ok := m.Data.(metricdata.Histogram[float64])
			if !ok {
				continue
			}
			for _, point := range hist.DataPoints {
				label, ok := point.Attributes.Value(attribute.Key("outcome"))
				if !ok {
					continue
				}
				if point.Attributes.Len() != 1 {
					t.Fatalf("unexpected latency dimensions: %v", point.Attributes)
				}
				points[m.Name+"/"+label.AsString()] = point
			}
		}
	}
	for key, want := range map[string]uint64{"prepare_seconds/success": 3, "prepare_seconds/error": 2, "invoke_seconds/success": 3, "invoke_seconds/error": 1, "rest_wait_seconds/success": 3, "rest_wait_seconds/error": 1} {
		if got := points["vmcp_wasm_"+key].Count; got != want {
			t.Errorf("%s count %d, want %d", key, got, want)
		}
	}
	wait := points["vmcp_wasm_rest_wait_seconds/success"].Sum
	if wait <= 0 || wait > points["vmcp_wasm_invoke_seconds/success"].Sum || points["vmcp_wasm_rest_wait_seconds/error"].Sum != 0 {
		t.Fatal("invalid REST wall time", wait)
	}
}
