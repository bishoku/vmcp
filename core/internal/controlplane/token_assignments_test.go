package controlplane_test

import (
	"context"
	"testing"
)

func TestTokenAssignmentBatch(t *testing.T) {
	a := setup(t)
	read := assignmentRole(t, a, "basic-read", "upstreams.read")
	edit := assignmentRole(t, a, "basic-edit", "upstreams.update")
	revision := func() int64 {
		var n int64
		if err := a.pool.QueryRow(context.Background(), "SELECT revision FROM config_revision").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := revision()
	base := "/api/v1/admin-tokens"
	path := base + "/deploy/assignments"
	grant := map[string]any{"roleIds": []string{read, edit}, "scope": map[string]string{"kind": "tenant"}, "enabled": true}
	versions := map[string]int{read: 1, edit: 1}
	body := map[string]any{"slug": "deploy", "scope": "read", "assignments": []any{grant, grant}, "roleVersions": versions}
	a.expect(422, "POST", base, body)
	a.expect(404, "GET", base+"/deploy", nil)
	body["assignments"] = []any{grant}
	versions[read] = 2
	a.expect(412, "POST", base, body)
	versions[read] = 1
	_, created := a.expect(201, "POST", base, body)
	h := map[string]string{"Authorization": "Bearer " + created["token"].(string)}
	for _, method := range []string{"GET", "PATCH"} {
		if code, _, _ := a.do(method, path, nil, h); code != 403 {
			t.Fatal(method, code)
		}
	}
	if code, _, _ := a.do("GET", "/api/v1/upstreams", nil, h); code != 200 {
		t.Fatal(code)
	}
	headers, snapshot := a.expect(200, "GET", path, nil)
	tag := headers.Get("ETag")
	item := snapshot["items"].([]any)[0].(map[string]any)
	ref := map[string]any{"id": item["id"], "version": item["version"]}
	remove := map[string]any{"remove": []any{ref}}
	assignmentCall(t, a, 428, "PATCH", path, remove, "")
	grant["id"] = item["id"]
	grant["version"] = item["version"]
	grant["roleIds"] = []string{edit}
	updated := assignmentCall(t, a, 200, "PATCH", path, map[string]any{"update": []any{grant}, "roleVersions": map[string]int{edit: 1}}, tag)
	assignmentCall(t, a, 412, "PATCH", path, remove, tag)
	if code, _, _ := a.do("GET", "/api/v1/upstreams", nil, h); code != 403 {
		t.Fatal(code)
	}
	ref["version"] = 2
	assignmentCall(t, a, 200, "PATCH", path, remove, `"`+updated["etag"].(string)+`"`)
	if revision() != before {
		t.Fatal("runtime revision changed")
	}
}

func TestTokenAssignmentIsolation(t *testing.T) {
	a, _, _ := controlAuditFixture(t)
	base := "/api/v1/admin-tokens"
	a.expect(201, "POST", "/api/v1/upstreams", map[string]any{"slug": "other", "name": "Other", "url": a.fixture.URL, "ownerTeam": "before"})
	var crm string
	if err := a.pool.QueryRow(context.Background(), "SELECT id::text FROM upstreams WHERE slug='crm'").Scan(&crm); err != nil {
		t.Fatal(err)
	}
	role := assignmentRole(t, a, "crm-editor", "upstreams.read", "upstreams.update")
	grant := map[string]any{"roleIds": []string{role}, "scope": map[string]string{"kind": "upstream", "id": crm}, "enabled": true}
	versions := map[string]int{role: 1}
	body := map[string]any{"slug": "worker", "scope": "read", "assignments": []any{grant}, "roleVersions": versions}
	operator, id := payloadReader(t, a)
	op := assignmentCall(t, a, 200, "GET", "/api/v1/roles/platform-operator", nil, "")
	other := assignmentCall(t, a, 201, "POST", "/api/v1/role-assignments", assignmentInput(op["id"].(string), id, map[string]any{"kind": "tenant"}), "")
	if code, _, _ := a.do("POST", base, body, map[string]string{"Authorization": "Bearer " + operator}); code != 403 {
		t.Fatal("operator assigned roles", code)
	}
	body["scope"] = "admin"
	a.expect(422, "POST", base, body)
	body["scope"] = "read"
	grant["principal"] = map[string]string{"kind": "control_token", "id": id}
	a.expect(422, "POST", base, body)
	delete(grant, "principal")
	_, created := a.expect(201, "POST", base, body)
	path := base + "/worker/assignments"
	h := map[string]string{"Authorization": "Bearer " + created["token"].(string)}
	code, _, page := a.do("GET", "/api/v1/upstreams", nil, h)
	if code != 200 || len(page["items"].([]any)) != 1 || page["items"].([]any)[0].(map[string]any)["slug"] != "crm" {
		t.Fatal("scope", code)
	}
	if code, _, _ := a.do("PATCH", "/api/v1/upstreams/crm", map[string]string{"name": "changed"}, h); code != 200 {
		t.Fatal(code)
	}
	for _, path := range []string{"/api/v1/upstreams/other", "/api/v1/virtual-servers/chat"} {
		if code, _, _ := a.do("PATCH", path, map[string]string{"name": "changed"}, h); code != 403 && code != 404 {
			t.Fatal(path, code)
		}
	}
	headers, snapshot := a.expect(200, "GET", path, nil)
	tag := headers.Get("ETag")
	remove := map[string]any{"remove": []any{map[string]any{"id": other["id"], "version": 1}}}
	assignmentCall(t, a, 412, "PATCH", path, remove, tag)
	item := snapshot["items"].([]any)[0].(map[string]any)
	assignmentCall(t, a, 200, "PUT", "/api/v1/role-assignments/"+item["id"].(string), assignmentInput(role, item["principal"].(map[string]any)["id"].(string), map[string]any{"kind": "tenant"}), `"1"`)
	assignmentCall(t, a, 412, "PATCH", path, map[string]any{"add": []any{grant}, "roleVersions": versions}, tag)
	a.expect(200, "POST", base+"/worker/revoke", nil)
	headers, _ = a.expect(200, "GET", path, nil)
	assignmentCall(t, a, 409, "PATCH", path, remove, headers.Get("ETag"))
	_, rotated := a.expect(200, "POST", base+"/worker/rotate", nil)
	if code, _, _ := a.do("GET", "/api/v1/upstreams", nil, map[string]string{"Authorization": "Bearer " + rotated["token"].(string)}); code != 200 {
		t.Fatal(code)
	}
	a.expect(204, "DELETE", base+"/worker", nil)
	a.expect(201, "POST", base, map[string]string{"slug": "worker"})
	_, next := a.expect(200, "GET", path, nil)
	if len(next["items"].([]any)) != 0 {
		t.Fatal("recreated token inherited grants")
	}
}
