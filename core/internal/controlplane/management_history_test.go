package controlplane_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManagementHistory(t *testing.T) {
	a := setup(t)
	const path = "/api/v1/access/changes"
	a.expect(201, "POST", "/api/v1/upstreams", a.upstream())
	a.expect(409, "POST", "/api/v1/upstreams", a.upstream())
	put := a.upstream()
	delete(put, "headers")
	a.expect(200, "PUT", "/api/v1/upstreams/fx", put)
	a.expect(200, "PATCH", "/api/v1/upstreams/fx", map[string]any{"name": "Updated", "headers": map[string]string{"Authorization": "replacement-secret"}})
	_, page := a.expect(200, "GET", path+"?type=upstream&slug=fx&limit=5", nil)
	if page["total"] != float64(2) {
		t.Fatalf("unexpected history %v", page)
	}
	first := page["items"].([]any)[0].(map[string]any)
	_, d := a.expect(200, "GET", path+"/"+first["id"].(string), nil)
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "replacement-secret") || strings.Contains(string(b), "up-secret") || !strings.Contains(string(b), `"redacted":true`) || !strings.Contains(string(b), `"old":"Fixture"`) {
		t.Fatal("incorrect change or unsafe detail")
	}
	a.expect(400, "GET", path+"?limit=51", nil)
	if code, _, _ := a.do("GET", path, nil, map[string]string{"Authorization": ""}); code != 401 {
		t.Fatal(code)
	}
}

func TestManagementAccessAndRollback(t *testing.T) {
	a := setup(t)
	const path = "/api/v1/access/changes"
	_, reader := a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": "reader", "scope": "read"})
	for _, url := range []string{path, path + "/1"} {
		if code, _, _ := a.do("GET", url, nil, map[string]string{"Authorization": "Bearer " + reader["token"].(string)}); code != 403 {
			t.Fatalf("reader status %d", code)
		}
	}
	_, admin := a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": "writer", "scope": "admin"})
	secret := admin["token"].(string)
	if code, _, _ := a.do("POST", "/api/v1/upstreams", a.upstream(), map[string]string{"Authorization": "Bearer " + secret}); code != 201 {
		t.Fatal(code)
	}
	_, page := a.expect(200, "GET", path+"?actor="+secret[:12], nil)
	if page["total"] != float64(1) {
		t.Fatal("prefix lookup failed")
	}
	first := page["items"].([]any)[0].(map[string]any)
	if first["auditOperationId"] == nil {
		t.Fatal("missing audit link")
	}
	_, err := a.pool.Exec(t.Context(), "ALTER TABLE management_changes ADD CONSTRAINT reject_test_write CHECK (false) NOT VALID")
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := a.do("PATCH", "/api/v1/upstreams/fx", map[string]any{"name": "must roll back"}, nil); code < 400 {
		t.Fatal("write unexpectedly succeeded")
	}
	_, u := a.expect(200, "GET", "/api/v1/upstreams/fx", nil)
	if u["name"] != "Fixture" {
		t.Fatal("configuration escaped rollback")
	}
}

func TestManagementDirectTargets(t *testing.T) {
	a := setup(t)
	const path = "/api/v1/access/changes"
	a.expect(201, "POST", "/api/v1/upstreams", a.upstream())
	a.expect(200, "POST", "/api/v1/upstreams/fx/refresh-tools", nil)
	a.expect(201, "POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{{"upstream": "fx", "tool": "echo", "alias": "say"}}})
	a.expect(204, "DELETE", "/api/v1/upstreams/fx?force=true", nil)
	_, p := a.expect(200, "GET", path+"?type=virtual-server&slug=vs", nil)
	if p["total"] != float64(1) {
		t.Fatal("indirect changes must not create history")
	}
	_, p = a.expect(200, "GET", path+"?type=upstream", nil)
	if p["total"] != float64(3) {
		t.Fatalf("expected create, refresh and delete, got %v", p)
	}
	a.expect(204, "POST", "/api/v1/revocations/jwts", map[string]any{"token": "private-jwt"})
	a.expect(204, "POST", "/api/v1/revocations/sessions", map[string]any{"subject": "absent"})
	_, p = a.expect(200, "GET", path+"?action=revoke", nil)
	if p["total"] != float64(1) {
		t.Fatalf("unexpected revocations %v", p)
	}
}

func TestManagementCreateRoleAndDirectWrites(t *testing.T) {
	a := setup(t)
	check := func(kind, action string) {
		t.Helper()
		_, page := a.expect(200, "GET", "/api/v1/access/changes?type="+kind+"&action="+action, nil)
		if page["total"] != float64(1) {
			t.Fatalf("expected one %s %s change, got %v", kind, action, page["total"])
		}
	}
	a.expect(201, "POST", "/api/v1/roles", map[string]any{"slug": "reviewer", "name": "Reviewer", "permissions": []string{"audit.events.read"}})
	check("role", "create")
	a.expect(201, "POST", "/api/v1/upstreams", a.upstream())
	u := a.upstream()
	u["name"] = "New name"
	a.expect(200, "PUT", "/api/v1/upstreams/fx", u)
	check("upstream", "update")
	a.expect(200, "POST", "/api/v1/upstreams/fx/refresh-tools", nil)
	a.expect(201, "POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{{"upstream": "fx", "tool": "echo"}}})
	a.expect(200, "POST", "/api/v1/tool-grants", map[string]any{"virtualServer": "vs", "upstream": "fx", "tool": "echo", "status": "approved"})
	check("tool-grant", "create")
	b := map[string]any{"slug": "billing", "conditions": []map[string]string{{"claim": "azp", "op": "equals", "value": "billing-bot"}}, "virtualServers": []string{"vs"}}
	a.expect(201, "POST", "/api/v1/identity-bindings", b)
	b["description"] = "Updated binding"
	a.expect(200, "PUT", "/api/v1/identity-bindings/billing", b)
	check("identity-binding", "update")
	a.expect(204, "DELETE", "/api/v1/identity-bindings/billing", nil)
	a.expect(204, "DELETE", "/api/v1/virtual-servers/vs", nil)
	check("virtual-server", "delete")
	const shared = "/api/v1/invocation-security/shared-services"
	_, current := a.expect(200, "GET", shared, nil)
	a.expect(200, "PUT", shared, map[string]any{"revision": current["revision"], "services": map[string]any{"shared": map[string]string{"url": "https://shared.example/check", "approvalOrigin": "https://shared.example", "token": "private-service-token"}}})
	check("invocation-security", "update")
}
