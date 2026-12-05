package restapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/tlsconf"
)

func TestExecuteWireContract(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	for _, tt := range []struct {
		name                         string
		status                       int
		body, format, value, message string
	}{
		{"null", 200, "null", "", "null", ""},
		{"no content", 204, "", "", "null", ""},
		{"empty text", 204, "", "text", `""`, ""},
		{"large numbers", 200, `[9007199254740993,1.20]`, "", `[9007199254740993,1.20]`, ""},
		{"nested error flag is data", 200, `{"isError":true}`, "", `{"isError":true}`, ""},
		{"extra JSON", 200, "null true", "", "", "REST service returned invalid JSON"},
		{"redirect", 307, "private", "", "", "REST service returned HTTP 307"},
		{"unauthorized", 401, "private", "", "", "REST service returned HTTP 401"},
		{"limited", 429, "private", "", "", "REST service returned HTTP 429"},
		{"server error", 500, "private", "", "", "REST service returned HTTP 500"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			cfg := baseConfig()
			cfg.Operations[0].ResponseSchema = nil
			cfg.Operations[0].ResponseFormat = tt.format
			c := compile(t, srv.URL, cfg)
			got, err := c.Execute(t.Context(), srv.URL, "lookup", json.RawMessage(`{"id":1}`), nil, tlsconf.Settings{}, Identity{}, nil)
			if err != nil || calls.Load() != 1 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			structured := `{"result":` + tt.value + `}`
			want := `{"content":[{"text":` + strconv.Quote(structured) + `,"type":"text"}],"structuredContent":` + structured + `}`
			if tt.message != "" {
				want = `{"content":[{"text":` + strconv.Quote(tt.message) + `,"type":"text"}],"isError":true}`
			}
			if string(got) != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		})
	}
}

func TestExecutePreDispatchFailures(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected dispatch") }))
	defer srv.Close()
	c := compile(t, srv.URL, baseConfig())
	denied := errors.New("authorization changed")
	checks := 0
	guard := func() error { checks++; return denied }
	call := func(args string) (json.RawMessage, error) {
		return c.Execute(context.Background(), srv.URL, "lookup", json.RawMessage(args), nil, tlsconf.Settings{}, Identity{}, guard)
	}
	got, err := call("{}")
	if err != nil || checks != 0 || string(got) != `{"content":[{"text":"arguments do not match the operation input schema","type":"text"}],"isError":true}` {
		t.Fatalf("invalid arguments: %s %v checks=%d", got, err, checks)
	}
	got, err = call(`{"id":1}`)
	if !errors.Is(err, denied) || got != nil || checks != 1 {
		t.Fatalf("denied: %s %v checks=%d", got, err, checks)
	}
}
