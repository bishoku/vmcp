package managedcerts

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestInspectionUsesSavedTrustPath(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	dir := t.TempDir()
	t.Setenv("SSL_CERT_DIR", dir)
	t.Setenv("SSL_CERT_FILE", filepath.Join(dir, "unused"))
	issue := func(n int64, isCA bool, parent *x509.Certificate, signer *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(n), Subject: pkix.Name{CommonName: big.NewInt(n).String()}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: isCA, KeyUsage: x509.KeyUsageDigitalSignature}
		if isCA {
			cert.KeyUsage |= x509.KeyUsageCertSign
		} else {
			cert.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		}
		if parent == nil {
			parent, signer = cert, key
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, parent, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		cert, err = x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return cert, key
	}
	root, rk := issue(1, true, nil, nil)
	intermediate, ik := issue(2, true, root, rk)
	leaf, lk := issue(3, false, intermediate, ik)
	for _, tc := range []struct {
		name             string
		sendIntermediate bool
		trust            []*x509.Certificate
		anchor           *x509.Certificate
	}{
		{"via root", true, []*x509.Certificate{root}, root},
		{"via saved intermediate", false, []*x509.Certificate{root, intermediate}, intermediate},
		{"missing intermediate", false, []*x509.Certificate{root}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain := [][]byte{leaf.Raw}
			if tc.sendIntermediate {
				chain = append(chain, intermediate.Raw)
			}
			srv := httptest.NewUnstartedServer(nil)
			srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: chain, PrivateKey: lk}}}
			srv.StartTLS()
			defer srv.Close()
			var saved []Certificate
			for _, c := range tc.trust {
				saved = append(saved, Describe(c))
			}
			result, err := Inspect(t.Context(), srv.URL, saved)
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Presented) != len(chain) {
				t.Fatal("unexpected presented chain")
			}
			if tc.anchor == nil {
				if result.Reason == "" || len(result.VerifiedPath) != 0 {
					t.Fatal("accepted incomplete chain")
				}
				return
			}
			path := result.VerifiedPath
			if len(path) == 0 || path[len(path)-1].Fingerprint != Describe(tc.anchor).Fingerprint {
				t.Fatal("unexpected trust anchor", result.Reason)
			}
		})
	}
}
