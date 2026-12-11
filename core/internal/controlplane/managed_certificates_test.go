package controlplane_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/controlplane"
	"github.com/bishoku/vmcp/core/internal/store"
)

func TestManagedCertificates(t *testing.T) {
	a := setup(t, func(s *controlplane.Server) { s.ManagedCertificates = true })
	const path = "/api/v1/certificates"
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("inspection issued HTTP request") }))
	defer target.Close()
	cert := target.Certificate()
	if _, err := x509.ParseCertificate(cert.Raw); err != nil {
		t.Fatal(err)
	}
	raw := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
	body := map[string]string{"name": "Test certificate", "pem": raw}
	_, preview := a.expect(200, "POST", path+"/preview", body)
	a.expect(422, "POST", path, map[string]string{"name": "Invalid", "pem": raw + "-----BEGIN PRIVATE KEY-----"})
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "")
	a.expect(422, "POST", path+"/inspect", map[string]string{"url": target.URL})
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	_, before := a.expect(200, "POST", path+"/inspect", map[string]string{"url": target.URL})
	if before["verifiedPath"] != nil {
		t.Fatal("unexpected trust")
	}
	_, created := a.expect(201, "POST", path, body)
	id := created["id"].(string)
	if created["fingerprint"] != preview["fingerprint"] {
		t.Fatal("fingerprint changed")
	}
	a.expect(409, "POST", path, body)
	_, after := a.expect(200, "POST", path+"/inspect", map[string]string{"url": target.URL})
	if len(after["verifiedPath"].([]any)) != 1 {
		t.Fatal("missing direct leaf trust")
	}
	a.expect(200, "GET", path+"/expiry", nil)
	body["name"] = "Renamed"
	a.expect(200, "PUT", path+"/"+id, body)
	_, reader := a.expect(201, "POST", "/api/v1/admin-tokens", map[string]string{"slug": "cert-reader", "scope": "read"})
	code, _, _ := a.do("GET", path, nil, map[string]string{"Authorization": "Bearer " + reader["token"].(string)})
	if code != 403 {
		t.Fatalf("non-admin read: %d", code)
	}
	a.expect(204, "DELETE", path+"/"+id, nil)
	_, after = a.expect(200, "POST", path+"/inspect", map[string]string{"url": target.URL})
	if after["verifiedPath"] != nil {
		t.Fatal("removed leaf still trusted")
	}
}

func TestCertificateValidityAndRevision(t *testing.T) {
	a := setup(t, func(s *controlplane.Server) { s.ManagedCertificates = true })
	const path = "/api/v1/certificates"
	before, err := store.Revision(t.Context(), a.pool)
	if err != nil {
		t.Fatal(err)
	}
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i, tc := range []struct {
		name       string
		start, end time.Duration
		status     int
	}{
		{"expired", -48 * time.Hour, -time.Hour, 422},
		{"expiring", -time.Hour, 30 * 24 * time.Hour, 201},
		{"future", 48 * time.Hour, 90 * 24 * time.Hour, 201},
	} {
		cert := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), NotBefore: now.Add(tc.start), NotAfter: now.Add(tc.end)}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, key)
		if err != nil {
			t.Fatal(err)
		}
		body := map[string]string{"name": tc.name, "pem": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
		a.expect(tc.status, "POST", path, body)
	}
	_, summary := a.expect(200, "GET", path+"/expiry", nil)
	if summary["expired"] != float64(0) || summary["expiring"] != float64(1) {
		t.Fatal(summary)
	}
	after, err := store.Revision(t.Context(), a.pool)
	if err != nil || before != after {
		t.Fatalf("runtime revision %d -> %d: %v", before, after, err)
	}
}

func TestDisabledCertificateManagement(t *testing.T) {
	a := setup(t)
	const path = "/api/v1/certificates"
	_, list := a.expect(200, "GET", path, nil)
	if list["enabled"] != false || len(list["items"].([]any)) != 0 {
		t.Fatal(list)
	}
	_, summary := a.expect(200, "GET", path+"/expiry", nil)
	if summary["enabled"] != false || summary["expiring"] != float64(0) || summary["expired"] != float64(0) {
		t.Fatal(summary)
	}
	for _, suffix := range []string{"", "/inspect", "/preview"} {
		a.expect(403, "POST", path+suffix, map[string]string{})
	}
}
