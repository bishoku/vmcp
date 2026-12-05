package upstream

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCallerMetaPreservesProgressAndIsolatesRequests(t *testing.T) {
	original := WithRelay(context.Background(), Relay{Meta: json.RawMessage(`{"progressToken":"gateway-progress"}`)})
	one := WithCallerMeta(original, json.RawMessage(`{"bank/context":{"token":"one"}}`))
	two := WithCallerMeta(original, json.RawMessage(`{"bank/context":{"token":"two"}}`))
	for _, tc := range []struct {
		ctx  context.Context
		want string
	}{{one, "one"}, {two, "two"}} {
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(relayFrom(tc.ctx).Meta, &meta); err != nil {
			t.Fatal(err)
		}
		if string(meta["progressToken"]) != `"gateway-progress"` {
			t.Fatal("progress replaced")
		}
		var cc map[string]string
		_ = json.Unmarshal(meta["bank/context"], &cc)
		if cc["token"] != tc.want {
			t.Fatal("cross-call context")
		}
	}
	if string(relayFrom(original).Meta) != `{"progressToken":"gateway-progress"}` {
		t.Fatal("parent context mutated")
	}
}

func TestSwitchTargetReplacesCallerMeta(t *testing.T) {
	ctx := WithRelay(t.Context(), Relay{Meta: json.RawMessage(`{"progressToken":"gateway"}`)})
	first := WithCallerMeta(ctx, json.RawMessage(`{"private/context":{"secret":"one"}}`))
	second := WithCallerMeta(first, json.RawMessage(`{"other/context":{},"progressToken":"spoof"}`))
	if got := string(relayFrom(second).Meta); got != `{"other/context":{},"progressToken":"gateway"}` {
		t.Fatal(got)
	}
	if got := string(relayFrom(WithCallerMeta(first, nil)).Meta); got != `{"progressToken":"gateway"}` {
		t.Fatal(got)
	}
}
