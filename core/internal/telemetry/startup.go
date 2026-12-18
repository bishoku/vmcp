package telemetry

import (
	"crypto/x509"
	"errors"
	"net/url"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
)

// StartupError carries only safe labels. Database and HTTP errors may contain credentials.
type StartupError struct {
	Stage, Reason, Host string
	detail              string
}

func (e *StartupError) Error() string { return e.Stage + ": " + e.Reason }
func Startup(stage string, err error, endpoint string) error {
	var classified *StartupError
	if errors.As(err, &classified) {
		return classified
	}
	reason, _ := netpolicy.Diagnostic(err)
	var databaseError *pgconn.PgError
	var unknown x509.UnknownAuthorityError
	var name x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &databaseError):
		reason = "postgres_" + databaseError.Code
	case errors.As(err, &unknown):
		reason = "tls_unknown_authority"
	case errors.As(err, &name):
		reason = "tls_hostname_mismatch"
	case errors.As(err, &invalid):
		reason = "tls_certificate_invalid"
	case errors.Is(err, syscall.EADDRINUSE):
		reason = "address_in_use"
	case reason == "transport_error":
		reason = "initialization_failed"
	}
	host := ""
	if u, e := url.Parse(endpoint); e == nil {
		host = u.Hostname()
	}
	if (stage == "oidc_setup" || stage == "agent_oidc_setup") && strings.HasPrefix(err.Error(), "oidc discovery:") {
		stage = "oidc_discovery"
	}
	if stage == "agent_oidc_setup" && strings.HasPrefix(err.Error(), "agent oidc discovery:") {
		stage = "oidc_discovery"
	}
	return &StartupError{stage, reason, host, logdiag.Error(err)}
}

// StartupConfig accepts only locally constructed messages containing safe setting names.
func StartupConfig(err error) error {
	return &StartupError{Stage: "configuration", Reason: logdiag.Error(err)}
}
