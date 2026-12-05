package restapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/tlsconf"
)

// Stop at the dispatch guard to measure preparation without network jitter.
func BenchmarkRESTPreparation(b *testing.B) {
	const base = "https://example.com"
	cfg := baseConfig()
	cfg.ForwardIdentity = true
	cfg.Operations[0] = Operation{Name: "send", Enabled: true, Method: "POST", Path: "/send", BodySchema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}}}`)}
	c, err := Compile(base, cfg, nil)
	if err != nil {
		b.Fatal(err)
	}
	args := json.RawMessage(`{"value":"` + strings.Repeat("a", 64<<10) + `"}`)
	b.Run("preview", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p, err := c.Preview(base, "send", args, nil)
			if err != nil || len(p.Body) != len(args) {
				b.Fatal(err)
			}
		}
	})
	b.Run("dispatch", func(b *testing.B) {
		stop := errors.New("stop before network")
		guard := func() error { return stop }
		id := Identity{Type: "oauth", Issuer: "issuer", Subject: "subject", Tenant: "tenant"}
		b.ReportAllocs()
		for b.Loop() {
			_, err := c.ExecuteOperation(b.Context(), base, "send", args, nil, tlsconf.Settings{}, id, guard)
			if !errors.Is(err, stop) {
				b.Fatal(err)
			}
		}
	})
}
