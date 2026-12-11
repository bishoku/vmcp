package controlplane_test

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bishoku/vmcp/core/internal/controlplane"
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
