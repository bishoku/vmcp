package main

import (
	"encoding/json"
	"github.com/bishoku/vmcp-tools/sdk"
	"testing"
)

func TestOverview(t *testing.T) {
	for _, due := range []string{"0", "7"} {
		count := 0
		c := sdk.Context{Batch: func(req []sdk.Request) ([]json.RawMessage, error) {
			count += len(req)
			switch req[0].Name {
			case "customer":
				return []json.RawMessage{[]byte(`{"account":"abc"}`)}, nil
			case "orders":
				if len(req) != 2 || req[1].Name != "payments" {
					t.Fatal(req)
				}
				return []json.RawMessage{[]byte("2"), []byte(due)}, nil
			case "risk":
				return []json.RawMessage{[]byte(`"high"`)}, nil
			}
			t.Fatal(req)
			return nil, nil
		}}
		out, err := overview(c, Input{"a"})
		want, n := Summary{Orders: 2}, 3
		if due == "7" {
			want.Overdue = 7
			want.Risk = "high"
			n++
		}
		if err != nil || out != want || count != n {
			t.Fatal(out, count, err)
		}
	}
}
