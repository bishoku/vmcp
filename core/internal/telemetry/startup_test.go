package telemetry

import (
	"crypto/x509"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestStartupDiscoveryRedactsEndpoint(t *testing.T) {
	const endpoint = "https://private:secret@issuer.example/discovery?token=secret"
	raw := fmt.Errorf("oidc discovery: %w", &url.Error{Op: "Get", URL: endpoint, Err: x509.UnknownAuthorityError{}})
	got := Startup("oidc_setup", raw, endpoint).(*StartupError)
	if strings.Contains(got.detail, "secret") || !strings.Contains(got.detail, "unknown authority") {
		t.Fatal(got.detail)
	}
	if got.Stage != "oidc_discovery" || got.Host != "issuer.example" || got.Reason != "tls_unknown_authority" {
		t.Fatal(got)
	}
}
