package wasmworker

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

func TestEmbeddedSDKReuse(t *testing.T) {
	path := os.Getenv("VMCP_TEST_RESET_PLUGIN")
	if path == "" {
		t.Skip("set VMCP_TEST_RESET_PLUGIN to the checked two-tool SDK template with vmcp_reset")
	}
	pkg, err := contract.Read(path)
	if err != nil {
		t.Fatal(err)
	}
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
	e, err := PrepareEmbedded(t.Context(), "example", pkg, Limits{Calls: 4, Bytes: 1 << 20, Timeout: 5 * time.Second}, cfg, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil || b.Reserved() != 0 {
			t.Fatal(err, b.Reserved())
		}
	})
	for _, tc := range []struct{ tool, id string }{{"account", "alice"}, {"overview", "bob"}, {"account", "carol"}} {
		tool, customerID := tc.tool, tc.id
		input, _ := json.Marshal(map[string]string{"id": customerID})
		customer, _ := json.Marshal(map[string]string{"account": customerID})
		out, err := e.Invoke(t.Context(), tool, input, func(_ context.Context, calls []workerwire.Call) ([]json.RawMessage, error) {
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
}
