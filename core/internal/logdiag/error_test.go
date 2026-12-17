package logdiag

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestInvalidDSN(t *testing.T) {
	err := pgconn.NewParseConfigError("SECRET", "parse failed", errors.New("SECRET"))
	if strings.Contains(Error(fmt.Errorf("connect: %w", err)), "SECRET") {
		t.Fatal("invalid DSN leaked")
	}
}
func TestNestedSigningKeyError(t *testing.T) {
	got := Text("failed to verify signature: fetching keys Get https://idp/certs?token=SECRET: connection refused password=SECRET")
	if !strings.Contains(got, "connection refused") || strings.Contains(got, "SECRET") {
		t.Fatal(got)
	}
}
func TestOIDCResponseOmitted(t *testing.T) {
	for _, prefix := range []string{
		"agent oidc discovery: 503",
		"oidc discovery: 403",
		"failed to verify signature: fetching keys oidc: get keys failed: 502",
		"failed to verify signature: fetching keys oidc: failed to decode keys:",
	} {
		got := Text(prefix + " Bad Gateway: private body\nmore")
		if got != prefix+" [response omitted]" || Text(got) != got {
			t.Errorf("unexpected diagnostic %q", got)
		}
	}
}
func TestError(t *testing.T) {
	for _, msg := range []string{"unexpected EOF", "unrecognized remote failure", "certificate signed by unknown authority", "token is expired", "peer refused request (503)"} {
		if got := Error(fmt.Errorf("operation: %w", errors.New(msg))); got != "operation: "+msg {
			t.Error(got)
		}
	}
	for _, msg := range []string{
		"postgres://user:SECRET@db:5432/db?sslkey=SECRET",
		"https://example.org/hooks/SECRET?sig=SECRET",
		"postgresql://user:SECRET%zz@db",
		"client_secret = 'SECRET with spaces'",
		"Authorization: Basic SECRET",
		"Cookie: session=SECRET; csrf=SECRET",
		"Bearer SECRET", "X-API-Key: SECRET",
		"{\"refresh_token\":\"SECRET\"}", "access_token=SECRET",
		"host=db password='hello SECRET' user=user",
		"vmcp_" + strings.Repeat("a", 37) + "SECRET",
		"eyJhbGciOiJIUzI1NiJ9.SECRET.signature",
		"-----BEGIN PRIVATE KEY-----\nSECRET",
	} {
		if got := Error(errors.New("denied: " + msg)); strings.Contains(got, "SECRET") || !strings.HasPrefix(got, "denied: ") {
			t.Errorf("leak or lost context %q", got)
		}
	}
	got := Error(errors.New("remote\r\n\x1b\u202e" + strings.Repeat("ş", 5000)))
	if !utf8.ValidString(got) || len(got) > MaxBytes || strings.ContainsAny(got, "\r\n\x1b\u202e") || !strings.HasSuffix(got, "[truncated]") {
		t.Fatal(got)
	}
}
