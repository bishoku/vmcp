package managedcerts

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/bishoku/vmcp/core/internal/netpolicy"
)

type Inspection struct {
	Presented    []Certificate `json:"presented"`
	VerifiedPath []Certificate `json:"verifiedPath,omitempty"`
	Reason       string        `json:"reason,omitempty"`
}

// configuredRoots builds the Linux trust view without stale entries in the initializer's directory.
func configuredRoots(records []Certificate) *x509.CertPool {
	roots := x509.NewCertPool()
	files := []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem", "/etc/pki/tls/cacert.pem", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "/etc/ssl/cert.pem"}
	if path := os.Getenv("SSL_CERT_FILE"); path != "" {
		files = []string{path}
	}
	for _, path := range files {
		if raw, err := os.ReadFile(path); err == nil {
			roots.AppendCertsFromPEM(raw)
			break
		}
	}
	dirs := filepath.SplitList(os.Getenv("SSL_CERT_DIR"))
	if len(dirs) == 0 {
		dirs = []string{"/etc/ssl/certs", "/etc/pki/tls/certs"}
	}
	for _, dir := range dirs {
		if dir == "" || filepath.Clean(dir) == Directory {
			continue
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if raw, err := os.ReadFile(path); err == nil {
				roots.AppendCertsFromPEM(raw)
			}
		}
	}
	for _, record := range records {
		roots.AppendCertsFromPEM([]byte(record.PEM))
	}
	return roots
}
func Inspect(ctx context.Context, rawURL string, records []Certificate) (Inspection, error) {
	var out Inspection
	if err := netpolicy.ValidateURL(rawURL); err != nil {
		return out, err
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return out, errors.New("an HTTPS URL is required")
	}
	policy, err := netpolicy.FromEnv()
	if err != nil {
		return out, err
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	raw, err := policy.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		_, detail := netpolicy.Diagnostic(err)
		return out, errors.New(detail)
	}
	defer raw.Close()
	// Inspection has no HTTP exchange or client credentials. Verify the peer independently against the saved configuration below.
	client := tls.Client(raw, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})
	if err := client.HandshakeContext(ctx); err != nil {
		_, detail := netpolicy.Diagnostic(err)
		return out, errors.New(detail)
	}
	peers := client.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return out, errors.New("server provided no certificate")
	}
	intermediates := x509.NewCertPool()
	for i, c := range peers {
		out.Presented = append(out.Presented, Describe(c))
		if i > 0 {
			intermediates.AddCert(c)
		}
	}
	paths, err := peers[0].Verify(x509.VerifyOptions{DNSName: u.Hostname(), Roots: configuredRoots(records), Intermediates: intermediates})
	if err != nil {
		out.Reason = err.Error()
		return out, nil
	}
	for _, c := range paths[0] {
		out.VerifiedPath = append(out.VerifiedPath, Describe(c))
	}
	return out, nil
}
