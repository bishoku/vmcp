package controlplane_test

import (
	"context"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
)

func TestConfigurationSelfAccessUsesLiveSourceAndFieldPolicy(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	configurationGrant(t, a, id, []string{"upstreams.read", "upstreams.update"}, "team", team, nil)

	headers := map[string]string{"Authorization": "Bearer " + token}
	checks := []any{
		map[string]any{"method": "GET", "path": "/upstreams/crm"},
		map[string]any{"method": "PATCH", "path": "/upstreams/crm", "body": map[string]any{"name": "Allowed"}},
		map[string]any{"method": "PATCH", "path": "/upstreams/crm", "body": map[string]any{"url": "https://private.invalid"}},
		map[string]any{"method": "GET", "path": "/upstreams/crm", "permission": "upstreams.connection.update"},
		map[string]any{"method": "GET", "path": "/roles"},
		map[string]any{"method": "GET", "path": "/upstreams/hidden"},
		map[string]any{"method": "GET", "path": "https://external.invalid/upstreams/crm"},
		map[string]any{"method": "GET", "path": "/upstreams/crm", "permission": "access.roles.manage"},
	}
	code, h, out := a.do("POST", "/api/v1/configuration-access", map[string]any{"checks": checks}, headers)
	if code != 200 || h.Get("Cache-Control") != "no-store" {
		t.Fatal(code, h, out)
	}
	allowed := out["allowed"].([]any)
	for i, want := range []bool{true, true, false, false, false, false, false, false} {
		if allowed[i] != want {
			t.Fatal(i, allowed)
		}
	}
	if _, exists := out["mode"]; exists {
		t.Fatal("removed mode leaked", out)
	}
	code, _, me := a.do("GET", "/api/v1/me", nil, headers)
	if code != 200 || me["configurationMode"] != nil {
		t.Fatal(code, me)
	}
	// Inspection must not execute even an allowed mutation.
	code, _, current := a.do("GET", "/api/v1/upstreams/crm", nil, headers)
	if code != 200 || current["name"] == "Allowed" {
		t.Fatal("capability check mutated data", current)
	}
	if _, err := a.pool.Exec(context.Background(), `UPDATE authorization_assignments SET enabled=false WHERE principal_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	code, _, out = a.do("POST", "/api/v1/configuration-access", map[string]any{"checks": checks}, headers)
	if code != 200 {
		t.Fatal(code, out)
	}
	for _, v := range out["allowed"].([]any) {
		if v != false {
			t.Fatal("revoked capabilities survived", out)
		}
	}
	code, _, _ = a.do("POST", "/api/v1/configuration-access", map[string]any{"principal": map[string]string{"id": "bootstrap"}, "checks": checks}, headers)
	if code != 422 {
		t.Fatal("caller identity injection accepted", code)
	}
}
func TestPermissionInspectionDoesNotCreateAuditEvents(t *testing.T) {
	a := setup(t)
	settings := settingsFor(t, a)
	settings.Mode = "strict"
	settings.Scopes["control"] = audit.Capture{Request: true, Response: true}
	settings.Scopes["reads"] = audit.Capture{Request: true, Response: true}
	a.expect(200, "PUT", "/api/v1/audit-settings", settings)

	_, out := a.expect(200, "POST", "/api/v1/configuration-access", map[string]any{"checks": []any{map[string]any{"method": "POST", "path": "/upstreams", "body": map[string]any{"slug": "probe-only", "url": a.fixture.URL, "headers": map[string]string{"Authorization": "probe-secret"}}}}})
	if out["allowed"].([]any)[0] != true {
		t.Fatal(out)
	}
	_, summary := a.expect(200, "GET", "/api/v1/me/permissions", nil)
	if summary["readable"].(map[string]any)["certificates"] != true {
		t.Fatal("admin certificate visibility", summary)
	}
	if summary["readable"].(map[string]any)["plugins"] != true {
		t.Fatal("admin plugin visibility", summary)
	}
	a.expect(200, "POST", "/api/v1/me/permissions/resolve", map[string]any{"resource": "upstreams", "targets": []string{"probe-only"}, "actions": []string{"update"}})
	var count int
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action IN ('POST /api/v1/configuration-access','GET /api/v1/me/permissions','POST /api/v1/me/permissions/resolve')`).Scan(&count); err != nil || count != 0 {
		t.Fatal("unexpected permission audit events", count, err)
	}
	status, _, _ := a.do("GET", "/api/v1/me/permissions", nil, map[string]string{"Authorization": "Bearer wrong"})
	if status != 401 {
		t.Fatal(status)
	}
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action='GET /api/v1/me/permissions' AND status='denied'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("missing authentication denial", count, err)
	}
	code, _, _ := a.do("GET", "/api/v1/upstreams/probe-only", nil, nil)
	if code != 404 {
		t.Fatal("probe executed a create", code)
	}
}

func TestConfigurationSelfAccessPreservesTokenRotationIdentityBoundary(t *testing.T) {
	a := setup(t)
	token, id := payloadReader(t, a)
	a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": "privileged", "scope": "admin"})
	a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": "other-assigned", "scope": "read"})
	configurationGrant(t, a, id, []string{"control_tokens.rotate"}, "tenant", nil, nil)
	if _, err := a.pool.Exec(context.Background(), `INSERT INTO authorization_assignments(role_ids,principal_kind,principal_id,scope_kind) SELECT role_ids,'control_token',(SELECT id::text FROM admin_tokens WHERE slug='other-assigned'),'tenant' FROM authorization_assignments WHERE principal_id=$1`, id); err != nil {
		t.Fatal(err)
	}

	var self string
	if err := a.pool.QueryRow(context.Background(), `SELECT slug FROM admin_tokens WHERE id::text=$1`, id).Scan(&self); err != nil {
		t.Fatal(err)
	}
	checks := []any{}
	for _, slug := range []string{"privileged", "other-assigned", self} {
		checks = append(checks, map[string]any{"method": "GET", "path": "/admin-tokens/" + slug, "permission": "control_tokens.rotate"}, map[string]any{"method": "POST", "path": "/admin-tokens/" + slug + "/rotate"})
	}
	code, _, out := a.do("POST", "/api/v1/configuration-access", map[string]any{"checks": checks}, map[string]string{"Authorization": "Bearer " + token})
	if code != 200 {
		t.Fatal(code, out)
	}
	for i, want := range []bool{false, false, false, false, true, true} {
		if out["allowed"].([]any)[i] != want {
			t.Fatal("token rotation escaped identity boundary", out)
		}
	}
}

func TestSessionAndTargetPermissionDiscovery(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	configurationGrant(t, a, id, []string{"upstreams.read", "upstreams.update"}, "team", team, nil)
	headers := map[string]string{"Authorization": "Bearer " + token}
	code, _, me := a.do("GET", "/api/v1/me", nil, headers)
	if code != 200 || me["permissionDiscovery"] != true {
		t.Fatal(code, me)
	}
	code, h, out := a.do("GET", "/api/v1/me/permissions", nil, headers)
	if code != 200 || h.Get("Cache-Control") != "no-store" || out["readable"].(map[string]any)["upstreams"] != true || out["readable"].(map[string]any)["plugins"] != false {
		t.Fatal(code, out)
	}
	query := map[string]any{"resource": "upstreams", "targets": []string{"crm", "missing"}, "actions": []string{"update", "connection.update"}}
	check := func(want int) {
		t.Helper()
		code, h, out := a.do("POST", "/api/v1/me/permissions/resolve", query, headers)
		if code != 200 || h.Get("Cache-Control") != "no-store" {
			t.Fatal(code, out)
		}
		decisions := out["permissions"].(map[string]any)
		got := decisions["crm"].([]any)
		if len(got) != want || (want == 1 && got[0] != "update") || len(decisions["missing"].([]any)) != 0 {
			t.Fatal(out)
		}
	}
	check(1)
	if _, err := a.pool.Exec(context.Background(), `UPDATE authorization_assignments SET enabled=false WHERE principal_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	check(0)
	code, _, _ = a.do("PATCH", "/api/v1/upstreams/crm", map[string]any{"name": "Denied"}, headers)
	if code != 403 {
		t.Fatal(code)
	}
	var denied int
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE status='denied' AND action='PATCH /api/v1/upstreams/{slug}'`).Scan(&denied); err != nil || denied != 1 {
		t.Fatal("actual denial not audited", denied, err)
	}
	query["principal"] = "another-user"
	code, _, _ = a.do("POST", "/api/v1/me/permissions/resolve", query, headers)
	if code != 422 {
		t.Fatal(code)
	}
}
