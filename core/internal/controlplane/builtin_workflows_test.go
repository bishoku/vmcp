package controlplane_test

import (
	"context"
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
)

func assignDefaultRole(t *testing.T, a *api, token, slug, kind string, id any) {
	t.Helper()
	if _, err := a.pool.Exec(context.Background(), `INSERT INTO authorization_assignments(role_ids,principal_kind,principal_id,scope_kind,scope_id) SELECT ARRAY[id],'control_token',$1,$2,$3 FROM authorization_roles WHERE slug=$4 AND NOT builtin`, token, kind, id, slug); err != nil {
		t.Fatal(err)
	}
}
func TestBuiltinCredentialManagerScopedWorkflow(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	assignDefaultRole(t, a, id, "credential-manager", "team", team)
	headers := map[string]string{"Authorization": "Bearer " + token}
	a.expect(200, "POST", "/api/v1/projects", map[string]any{"slug": "other", "name": "Other", "ownerTeam": "after"})
	a.expect(201, "POST", "/api/v1/virtual-servers", map[string]any{"slug": "outside", "name": "Outside", "project": "other"})
	code, _, out := a.do("GET", "/api/v1/virtual-servers", nil, headers)
	if code != 200 || len(out["items"].([]any)) != 1 || out["items"].([]any)[0].(map[string]any)["slug"] != "chat" {
		t.Fatal("target picker scope", code, out)
	}
	code, _, out = a.do("POST", "/api/v1/agent-keys", map[string]any{"slug": "managed", "virtualServers": []string{"chat"}}, headers)
	if code != 201 {
		t.Fatal("create scoped credential", code, out)
	}
	code, _, out = a.do("POST", "/api/v1/agent-keys/managed/rotate", nil, headers)
	if code != 200 {
		t.Fatal("rotate scoped credential", code, out)
	}
	code, _, _ = a.do("POST", "/api/v1/agent-keys", map[string]any{"slug": "cross", "virtualServers": []string{"chat", "outside"}}, headers)
	if code != 403 {
		t.Fatal("cross-team credential accepted", code)
	}
	code, _, _ = a.do("PATCH", "/api/v1/virtual-servers/chat", map[string]any{"name": "Forbidden"}, headers)
	if code != 403 {
		t.Fatal("picker read became write", code)
	}
}
func TestBuiltinVirtualServerEditorScopedWorkflow(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	assignDefaultRole(t, a, id, "virtual-server-editor", "team", team)
	headers := map[string]string{"Authorization": "Bearer " + token}
	code, _, out := a.do("GET", "/api/v1/projects", nil, headers)
	if code != 200 || len(out["items"].([]any)) != 1 {
		t.Fatal("scoped project picker", code, out)
	}
	code, _, out = a.do("GET", "/api/v1/tool-catalog", nil, headers)
	if code != 200 {
		t.Fatal("shared catalog", code, out)
	}
	code, _, out = a.do("POST", "/api/v1/virtual-servers", map[string]any{"slug": "draft", "name": "Draft", "project": "product", "tools": []any{}}, headers)
	if code != 201 {
		t.Fatal("create draft", code, out)
	}
	for _, patch := range []map[string]any{{"enabled": true}, {"authRequired": false}, {"project": "default"}} {
		code, _, _ = a.do("PATCH", "/api/v1/virtual-servers/draft", patch, headers)
		if code != 403 {
			t.Fatal("draft editor gained protected field", patch, code)
		}
	}
	for _, path := range []string{"/api/v1/upstreams", "/api/v1/roles", "/api/v1/agent-keys"} {
		code, _, _ = a.do("GET", path, nil, headers)
		if code != 403 {
			t.Fatal("unrelated read", path, code)
		}
	}
}
func TestBuiltinAutomationResourceDeploymentAndBoundaries(t *testing.T) {
	a := setup(t)
	token, id := payloadReader(t, a)
	assignDefaultRole(t, a, id, "automation-deployer", "tenant", nil)
	headers := map[string]string{"Authorization": "Bearer " + token}
	code, _, out := a.do("GET", "/api/v1/export", nil, headers)
	if code != 200 {
		t.Fatal("export dependencies", code, out)
	}
	doc := map[string]any{"apiVersion": "vmcp/v1", "upstreams": []any{map[string]any{"slug": "deployed", "name": "Deployed", "url": a.fixture.URL}}, "virtualServers": []any{}}
	for _, query := range []string{"dryRun=true&refreshTools=false", "refreshTools=false"} {
		code, _, out = a.do("POST", "/api/v1/apply?"+query, doc, headers)
		if code != 200 {
			t.Fatal("resource apply", query, code, out)
		}
	}
	code, _, _ = a.do("POST", "/api/v1/apply?prune=true&refreshTools=false", doc, headers)
	if code != 403 {
		t.Fatal("deployment became destructive prune", code)
	}
	for _, path := range []string{"/api/v1/roles", "/api/v1/admin-tokens", "/api/v1/audit-events"} {
		code, _, _ = a.do("GET", path, nil, headers)
		if code != 403 {
			t.Fatal("deployment gained unrelated data", path, code)
		}
	}
}

func TestScopedCreationActivation(t *testing.T) {
	for _, family := range []string{"upstreams", "virtual-servers"} {
		t.Run(family, func(t *testing.T) {
			a, team, _ := controlAuditFixture(t)
			token, id := payloadReader(t, a)
			headers := map[string]string{"Authorization": "Bearer " + token}
			body := map[string]any{"name": "Draft"}
			if family == "upstreams" {
				configurationGrant(t, a, id, []string{"upstreams.create", "upstreams.connection.update"}, "team", team, nil)
				body["ownerTeam"] = "before"
				body["url"] = a.fixture.URL
			} else {
				assignDefaultRole(t, a, id, "virtual-server-editor", "team", team)
				body["project"] = "product"
				body["tools"] = []any{}
			}
			path := "/api/v1/" + family
			for _, tc := range []struct {
				slug  string
				value any
				code  int
			}{{"omitted", nil, 201}, {"disabled", false, 201}, {"active", true, 403}} {
				body["slug"] = tc.slug
				if tc.value != nil {
					body["enabled"] = tc.value
				}
				code, _, out := a.do("POST", path, body, headers)
				if code != tc.code || code == 201 && out["enabled"] != false {
					t.Errorf("%s got %d enabled=%v", tc.slug, code, out["enabled"])
				}
			}
			delete(body, "enabled")
			if family == "virtual-servers" {
				var project string
				if err := a.pool.QueryRow(context.Background(), "SELECT id::text FROM projects WHERE slug='product'").Scan(&project); err != nil {
					t.Fatal(err)
				}
				configurationGrant(t, a, id, []string{"virtual_servers.publication.update"}, "project", project, nil)
				body["slug"] = "project-enabled"
				if code, _, out := a.do("POST", path, body, headers); code != 201 || out["enabled"] != true {
					t.Fatal("project activation", code, out)
				}
				a.expect(200, "POST", "/api/v1/projects", map[string]any{"slug": "sibling", "name": "Sibling", "ownerTeam": "before"})
				body["project"] = "sibling"
				body["slug"] = "sibling-disabled"
				if code, _, out := a.do("POST", path, body, headers); code != 201 || out["enabled"] != false {
					t.Fatal("activation outside project", code, out)
				}
			}
			body["slug"] = "authorized"
			_, out := a.expect(201, "POST", path, body)
			if out["enabled"] != true {
				t.Fatal("authorized default changed")
			}
		})
	}
}

func TestSameTeamRequestCannotRestoreDeniedGrant(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	configurationGrant(t, a, id, []string{"tool_grants.request"}, "team", team, nil)
	headers := map[string]string{"Authorization": "Bearer " + token}
	a.expect(200, "POST", "/api/v1/upstreams/crm/refresh-tools", nil)
	_, local := a.expect(200, "GET", "/api/v1/upstreams/crm/audit-settings", nil)
	name := local["toolNames"].([]any)[0].(string)
	serverPath := "/api/v1/virtual-servers/chat"
	h, _ := a.expect(200, "GET", serverPath, nil)
	if code, _, out := a.do("PATCH", serverPath, map[string]any{"tools": []any{map[string]any{"upstream": "crm", "tool": name}}}, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
		t.Fatal(code, out)
	}
	path := "/api/v1/tool-grants"
	g := map[string]any{"virtualServer": "chat", "upstream": "crm", "tool": name, "reason": "test"}
	version := 0
	check := func(want string) {
		t.Helper()
		var status string
		if err := a.pool.QueryRow(context.Background(), "SELECT status,version FROM tool_grants WHERE tool_name=$1", name).Scan(&status, &version); err != nil || status != want {
			t.Fatalf("want %s got %s, %v", want, status, err)
		}
		_, server := a.expect(200, "GET", serverPath, nil)
		if actual := server["tools"].([]any)[0].(map[string]any)["approvalStatus"]; actual != want {
			t.Fatalf("detail status %v, want %s", actual, want)
		}
		snap, err := store.LoadSnapshot(context.Background(), a.pool, a.control.Store.Box)
		if err != nil {
			t.Fatal(err)
		}
		if visible := len(snap.VirtualServers["chat"].Tools) > 0; visible != (want == "approved") {
			t.Fatalf("published=%t for %s", visible, want)
		}
	}
	write := func(status string, caller map[string]string) {
		t.Helper()
		g["status"] = status
		g["version"] = version
		if code, _, out := a.do("POST", path, g, caller); code != 200 {
			t.Fatal(code, out)
		}
	}
	write("pending", headers)
	check("approved")
	g["version"] = version
	g["status"] = "rejected"
	if code, _, _ := a.do("POST", path, g, nil); code != 403 {
		t.Fatalf("reject replaced revoke: %d", code)
	}
	write("revoked", nil)
	check("revoked")
	write("pending", headers)
	check("pending")
	role := assignmentRole(t, a, "reject-only", "tool_grants.read", "tool_grants.reject")
	assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", assignmentInput(role, id, map[string]any{"kind": "team", "id": team}), "")
	reviewHeaders := headers
	get := func(query string) map[string]any {
		t.Helper()
		code, _, out := a.do("GET", path+query, nil, reviewHeaders)
		if code != 200 {
			t.Fatal(code, out)
		}
		return out
	}
	page := get("?limit=1&upstream=crm&server=chat&status=pending&q=CHAT")
	if page["total"] != float64(1) || len(page["items"].([]any)) != 1 || page["counts"].(map[string]any)["pending"] != float64(1) {
		t.Fatal(page)
	}
	decisions := page["decisions"].(map[string]any)["crm"].(map[string]any)
	if decisions["approved"] != false || decisions["rejected"] != true || decisions["revoked"] != false {
		t.Fatal(decisions)
	}
	if get("?limit=1&queue=review")["total"] != float64(1) || get("?limit=1&queue=outgoing")["total"] != float64(0) {
		t.Fatal("review and outgoing queues must use independent permissions")
	}
	if get("?summary=pending")["pending"].(map[string]any)["crm"] != float64(1) || get("?limit=1&upstream=other")["total"] != float64(0) || len(get("?limit=1&offset=1")["items"].([]any)) != 0 {
		t.Fatal("grant filters or summary")
	}
	g["status"] = "rejected"
	g["version"] = version
	g["reason"] = " "
	if code, _, _ := a.do("POST", path, g, reviewHeaders); code != 422 {
		t.Fatal("blank rejection reason", code)
	}
	g["reason"] = "test"
	write("rejected", reviewHeaders)
	check("rejected")
	g["status"] = "pending"
	g["version"] = version
	if code, _, out := a.do("POST", path+"/bulk", map[string]any{"items": []any{g}}, headers); code != 200 {
		t.Fatal(code, out)
	}
	check("pending")
	write("pending", headers)
	check("pending")
	write("approved", nil)
	check("approved")
}

func TestUpstreamConnectionBoundary(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	assignDefaultRole(t, a, id, "upstream-maintainer", "team", team)
	headers := map[string]string{"Authorization": "Bearer " + token}
	path := "/api/v1/upstreams/crm"
	h, _ := a.expect(200, "GET", path, nil)
	headers["If-Match"] = h.Get("ETag")
	for _, field := range []string{"url", "fallbackUrls", "transport", "headers", "auth", "tls", "callerContext", "requestHeaderMappings", "rest"} {
		if code, _, _ := a.do("PATCH", path, map[string]any{field: nil}, headers); code != 403 {
			t.Fatalf("maintainer could submit %s: %d", field, code)
		}
	}
	if code, _, _ := a.do("PATCH", path, map[string]any{"url": "https://other.invalid/mcp"}, headers); code != 403 {
		t.Fatal("destination change", code)
	}
	check := func(want bool) {
		t.Helper()
		var checks []any
		for _, field := range []string{"url", "headers", "auth", "tls", "callerContext", "requestHeaderMappings", "rest"} {
			checks = append(checks, map[string]any{"method": "PATCH", "path": "/upstreams/crm", "body": map[string]any{field: map[string]any{}}})
		}
		checks = append(checks, map[string]any{"method": "PUT", "path": "/upstreams/crm/rest-quota"}, map[string]any{"method": "POST", "path": "/upstreams/crm/rest/preview"}, map[string]any{"method": "POST", "path": "/upstreams/crm/rest/test"})
		code, _, out := a.do("POST", "/api/v1/configuration-access", map[string]any{"checks": checks}, headers)
		if code != 200 {
			t.Fatal(code, out)
		}
		for i, v := range out["allowed"].([]any) {
			if v != (want && i < len(checks)-2) {
				t.Fatalf("unexpected decision %d: %v", i, out)
			}
		}
	}
	check(false)
	configurationGrant(t, a, id, []string{"upstreams.connection.update"}, "team", team, nil)
	check(true)
	if code, _, out := a.do("PATCH", path, map[string]any{"headers": map[string]string{"Authorization": "Bearer synthetic"}}, headers); code != 200 {
		t.Fatal(code, out)
	}
}

func TestCombinedManagersStayWithinTeam(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	token, id := payloadReader(t, a)
	role := func(slug string) string {
		return assignmentCall(t, a, 200, "GET", "/api/v1/roles/"+slug, nil, "")["id"].(string)
	}
	u, v := role("upstream-manager"), role("virtual-server-manager")
	in := map[string]any{"roleIds": []string{u, v}, "scope": map[string]any{"kind": "team", "id": team}, "principal": map[string]any{"kind": "control_token", "id": id}, "enabled": true}
	out := assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", in, "")
	check := func(want int, method, path string, body any) {
		t.Helper()
		code, _, result := a.do(method, "/api/v1/"+path, body, map[string]string{"Authorization": "Bearer " + token})
		if code != want {
			t.Fatalf("%s: %d want %d %v", path, code, want, result)
		}
	}
	check(200, "GET", "upstreams/crm", nil)
	check(200, "GET", "virtual-servers/chat", nil)
	check(200, "POST", "connection-tests", map[string]any{"url": a.fixture.URL})
	check(201, "POST", "upstreams", map[string]any{"slug": "own", "name": "Own", "ownerTeam": "before", "url": a.fixture.URL})
	check(403, "POST", "upstreams", map[string]any{"slug": "outside", "name": "Outside", "ownerTeam": "after", "url": a.fixture.URL})
	check(201, "POST", "virtual-servers", map[string]any{"slug": "own-server", "name": "Own", "project": "product"})
	check(403, "GET", "mock-provider", nil)
	in["roleIds"] = []string{v}
	assignmentCall(t, a, 200, "PUT", "/api/v1/role-assignments/"+out["id"].(string), in, `"1"`)
	check(403, "GET", "upstreams/crm", nil)
	check(403, "POST", "connection-tests", map[string]any{"url": a.fixture.URL})
	check(200, "GET", "virtual-servers/chat", nil)
}
