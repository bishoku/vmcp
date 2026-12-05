package wasmworker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/testworker"
	w "github.com/bishoku/vmcp/core/internal/workerwire"
)

func TestCLIWorker(t *testing.T) {
	path := os.Getenv("VMCP_TEST_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_PLUGIN to the two-tool CLI package")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	runtime := New()
	client := testworker.Start(t, runtime)
	spec := w.Spec{Key: w.Digest([]byte("one")), Digest: w.Digest(raw), Tool: "account", Settings: plugins.Defaults()}
	spec.Settings.TimeoutMS = 5000
	first, err := client.Prepare(ctx, spec, raw)
	if err != nil {
		t.Fatal(err)
	}
	spec.Key = w.Digest([]byte("two"))
	spec.Tool = "overview"

	var p struct {
		SourceCheck string `json:"sourceCheck"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.SourceCheck == "go-stateless-c0" {
		spec.Settings.Mode = "pooled"
		spec.Settings.AcceptSharedState = true
		spec.Settings.Pool = &plugins.Pool{Instances: 1, Waiting: 1, IdleSeconds: 30, LifetimeSeconds: 60, Uses: 2}
	}
	second, err := client.Prepare(ctx, spec, raw)
	if err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	shared := len(runtime.modules) == 1 && runtime.count == 2 && runtime.reserved == 128
	runtime.mu.Unlock()
	if !shared {
		t.Fatal("expected one compiled module and two independent reservations")
	}
	spec.Key = w.Digest([]byte("three"))
	if _, err := client.Prepare(ctx, spec, raw); !errors.Is(err, w.ErrBusy) {
		t.Fatal("capacity", err)
	}
	input := json.RawMessage(`{"id":"a"}`)
	var groups []int
	batch := func(_ context.Context, calls []w.Call) ([]json.RawMessage, error) {
		groups = append(groups, len(calls))
		values := map[string]string{"customer": `{"account":"abc"}`, "orders": "3", "payments": "6", "risk": `"high"`}
		out := make([]json.RawMessage, len(calls))
		for i, c := range calls {
			out[i] = json.RawMessage(values[c.Name])
		}
		return out, nil
	}
	for range 3 {
		groups = nil
		out, err := first.Invoke(ctx, input, batch)
		if err != nil || string(out) != `{"account":"abc"}` || !slices.Equal(groups, []int{1}) {
			t.Fatal("account", string(out), groups, err)
		}
		groups = nil
		out, err = second.Invoke(ctx, input, batch)
		if err != nil || !slices.Equal(groups, []int{1, 2, 1}) {
			t.Fatal("overview", string(out), groups, err)
		}
	}
	for _, r := range []*w.Remote{first, second} {
		if err := r.Release(ctx); err != nil {
			t.Fatal(err)
		}
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if len(runtime.modules) != 0 || runtime.count != 0 || runtime.reserved != 0 {
		t.Fatal("resources retained")
	}
}
