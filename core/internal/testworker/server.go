// Package testworker exercises the actual HTTP/2 listener with ephemeral mTLS.
package testworker

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/workerwire"
)

func Identities(t *testing.T) (workerwire.Identity, workerwire.Identity) {
	t.Helper()
	now := time.Now()
	cert := func(n int64) *x509.Certificate {
		return &x509.Certificate{SerialNumber: big.NewInt(n), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true}
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := cert(1)
	root.IsCA = true
	root.KeyUsage = x509.KeyUsageCertSign
	der, err := x509.CreateCertificate(rand.Reader, root, root, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	issue := func(n int64, name, peer string, usage x509.ExtKeyUsage) workerwire.Identity {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := cert(n)
		leaf.DNSNames = []string{name}
		leaf.ExtKeyUsage = []x509.ExtKeyUsage{usage}
		der, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		return workerwire.Identity{Certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, Roots: roots, Peer: peer}
	}
	return issue(2, "worker.test", "gateway.test", x509.ExtKeyUsageServerAuth), issue(3, "gateway.test", "worker.test", x509.ExtKeyUsageClientAuth)
}

func Start(t *testing.T, backend workerwire.Backend) *workerwire.Client {
	t.Helper()
	server, client := Identities(t)
	return Connect(t, backend, server, client)
}
func Connect(t *testing.T, backend workerwire.Backend, server, client workerwire.Identity) *workerwire.Client {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := workerwire.NewServer(l.Addr().String(), server, backend)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(l, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	c, err := workerwire.NewClient(l.Addr().String(), client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}
