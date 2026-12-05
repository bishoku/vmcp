package controlplane_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
)

const composites = "/api/v1/composite-upstreams"

func compositeREST(a *api, team string) {
	ops := []any{}
	for _, name := range []string{"first", "second", "unclassified", "unsafe"} {
		ops = append(ops, map[string]any{"name": name, "method": "GET", "path": "/" + name, "enabled": true, "readOnly": name != "unsafe"})
	}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "source", "ownerTeam": team, "name": "Source", "kind": "rest", "url": a.fixture.URL, "rest": map[string]any{"allowInsecureHttp": true, "operations": ops}}, 201)
	path := "/api/v1/upstreams/source/invocation-security"
	old := a.want("GET", path, nil, 200)
	read := map[string]any{"readOnly": true}
	a.want("PUT", path, map[string]any{"upstreamId": old["upstreamId"], "revision": old["revision"], "policy": map[string]any{"tools": map[string]any{"first": read, "second": read, "unsafe": read}}}, 200)
}

func draft(id string) store.CompositeDefinition {
	return store.CompositeDefinition{Slug: "summary", Name: "Summary", PluginID: id, Tools: []store.CompositeTool{
		{Name: "account", Bindings: []store.CompositeBinding{{Dependency: "customer", Upstream: "source", Operation: "first"}}},
		{Name: "overview", Bindings: []store.CompositeBinding{{Dependency: "lookup", Upstream: "source", Operation: "second"}}},
	}}
}

func TestCompositePersistence(t *testing.T) {
	a := setup(t)
	ctx := t.Context()
	compositeREST(a, "")
	v := upload(t, a, token, tenantUpload, testPackage(t, ""), 201)
	d := draft(v.ID)
	h, created := a.expect(201, "POST", composites, d)
	path := composites + "/summary"
	match := map[string]string{"If-Match": h.Get("ETag")}
	if created["sha256"] != v.Digest || !reflect.DeepEqual(created, a.want("GET", path, nil, 200)) {
		t.Fatal(created)
	}
	var count int
	if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM composite_dependencies e JOIN upstreams u ON u.id=e.target_id WHERE u.slug='source' AND e.target_version=u.version AND e.target_security_revision=u.invocation_security_revision AND octet_length(e.public_digest)=32 AND octet_length(e.internal_digest)=32`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	snap, err := store.LoadSnapshot(ctx, a.pool, a.control.Store.Box)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range snap.Upstreams {
		if u.Kind == "composite_rest" {
			t.Fatal("draft reached snapshot")
		}
	}
	a.want("POST", composites, d, 409)
	a.want("PUT", path, d, 428)
	a.want("PATCH", "/api/v1/upstreams/summary", map[string]any{"enabled": true}, 422)
	a.want("DELETE", "/api/v1/upstreams/source?force=true", nil, 409)
	before, err := store.Revision(ctx, a.pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*store.CompositeDefinition){
		func(d *store.CompositeDefinition) { d.Tools = nil },
		func(d *store.CompositeDefinition) { d.Tools[0].Name = "missing" },
		func(d *store.CompositeDefinition) { d.Tools[0] = d.Tools[1] },
		func(d *store.CompositeDefinition) { d.Tools[0].Bindings = nil },
		func(d *store.CompositeDefinition) { b := d.Tools[0].Bindings; d.Tools[0].Bindings = append(b, b...) },
		func(d *store.CompositeDefinition) { d.Tools[0].Bindings[0].Dependency = "lookup" },
		func(d *store.CompositeDefinition) { d.Tools[1].Bindings[0].Operation = "missing" },
		func(d *store.CompositeDefinition) { d.Tools[1].Bindings[0].Operation = "unclassified" },
		func(d *store.CompositeDefinition) { d.Tools[1].Bindings[0].Operation = "unsafe" },
		func(d *store.CompositeDefinition) { d.Tools[1].Bindings[0].Upstream = "summary" },
	} {
		bad := draft(v.ID)
		bad.Name = "must rollback"
		change(&bad)
		if code, _, out := a.do("PUT", path, bad, match); code != 422 {
			t.Fatalf("invalid mapping %+v got %d %v", bad, code, out)
		}
	}
	if after, err := store.Revision(ctx, a.pool); err != nil || after != before {
		t.Fatal("failed edit changed revision", err)
	}
	if !reflect.DeepEqual(created, a.want("GET", path, nil, 200)) {
		t.Fatal("failed edit changed draft")
	}
	d.Tools = d.Tools[:1]
	d.Tools[0].Bindings[0].Operation = "second"
	code, h, updated := a.do("PUT", path, d, match)
	if code != 200 || h.Get("ETag") == match["If-Match"] || !reflect.DeepEqual(updated, a.want("GET", path, nil, 200)) {
		t.Fatal(code, updated)
	}
	if code, _, _ := a.do("PUT", path, d, match); code != 412 {
		t.Fatal(code)
	}
	if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM composite_dependencies WHERE tool='account' AND operation='second'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE target='upstream:summary' AND stage='mutation' AND payload_state='disabled'").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	// Remove the independent invocation-policy deletion guard. The binding
	// must still prevent force deletion until the draft itself is removed.
	securityPath := "/api/v1/upstreams/source/invocation-security"
	current := a.want("GET", securityPath, nil, 200)
	a.want("PUT", securityPath, map[string]any{"upstreamId": current["upstreamId"], "revision": current["revision"], "policy": map[string]any{}}, 200)
	a.want("DELETE", "/api/v1/upstreams/source?force=true", nil, 409)
	a.want("DELETE", "/api/v1/upstreams/summary", nil, 204)
	a.want("DELETE", "/api/v1/upstreams/source", nil, 204)
	if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM composite_dependencies").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestCompositeScope(t *testing.T) {
	a := setup(t)
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://idp.example", "group": "owners"}, 200)
	compositeREST(a, "crm")
	v := upload(t, a, token, teamUpload, testPackage(t, ""), 201)
	for suffix, n := range map[string]int{"": 0, "?ownerTeam=crm": 1} {
		if items := a.want("GET", "/api/v1/composite-options"+suffix, nil, 200)["items"].([]any); len(items) != n {
			t.Fatal(items)
		}
	}
	d := draft(v.ID)
	a.want("POST", composites, d, 404)
	d.OwnerTeam = "crm"
	reader, _ := payloadReader(t, a)
	headers := map[string]string{"Authorization": "Bearer " + reader}
	if code, _, _ := a.do("POST", composites, d, headers); code != 403 {
		t.Fatal(code)
	}
	a.want("POST", composites, d, 201)
	if code, _, _ := a.do("GET", composites+"/summary", nil, headers); code != 403 {
		t.Fatal(code)
	}
	cfg := v.Configuration
	cfg.Enabled = false
	if code, _, out := a.do("PUT", "/api/v1/plugins/"+v.ID, cfg, map[string]string{"If-Match": `"1"`}); code != 200 {
		t.Fatal(code, out)
	}
	d.Slug = "other"
	a.want("POST", composites, d, 404)
	a.want("GET", composites+"/summary", nil, 200)
	a.want("GET", "/api/v1/upstreams/other", nil, 404)
	a.want("POST", composites, json.RawMessage(`{"tools":[{"name":"one","name":"two"}]}`), 422)
}

func TestCompositeDelegationAndIndependentBindings(t *testing.T) {
	a := setup(t)
	a.want("POST", "/api/v1/teams", map[string]any{"slug": "crm", "name": "CRM", "issuer": "https://idp.example", "group": "owners"}, 200)
	compositeREST(a, "crm")
	var team string
	if err := a.pool.QueryRow(t.Context(), "SELECT id::text FROM teams WHERE slug='crm'").Scan(&team); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Replace(testPackage(t, ""), []byte(`"lookup"`), []byte(`"customer"`), 1)
	v := upload(t, a, token, teamUpload, raw, 201)
	d := draft(v.ID)
	d.OwnerTeam = "crm"
	d.Tools[1].Bindings[0].Dependency = "customer"
	tok, id := payloadReader(t, a)
	configurationGrant(t, a, id, []string{"upstreams.create", "upstreams.update", "upstreams.read", "upstreams.connection.update", "upstreams.rest.manage"}, "team", team, nil)
	headers := map[string]string{"Authorization": "Bearer " + tok}
	check := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		code, _, out := a.do(method, path, body, headers)
		if code != want {
			t.Fatalf("%s %s got %d %v", method, path, code, out)
		}
		return out
	}
	check("GET", "/api/v1/composite-options?ownerTeam=crm", nil, 200)
	check("GET", "/api/v1/composite-options", nil, 403)
	check("POST", composites, d, 403)
	if _, err := a.pool.Exec(t.Context(), `INSERT INTO authorization_role_permissions(role_id,permission_id) SELECT id,'upstreams.catalog.read' FROM authorization_roles WHERE slug='config-test'`); err != nil {
		t.Fatal(err)
	}
	check("POST", composites, d, 201)
	got := check("GET", composites+"/summary", nil, 200)
	data, _ := json.Marshal(got["definition"])
	var stored store.CompositeDefinition
	if err := json.Unmarshal(data, &stored); err != nil || !reflect.DeepEqual(stored, d) {
		t.Fatal(stored, err)
	}
	check("GET", "/api/v1/plugins", nil, 403)
}

func TestCompositeSurvivesDeclarativePrune(t *testing.T) {
	a := setup(t)
	compositeREST(a, "")
	v := upload(t, a, token, tenantUpload, testPackage(t, ""), 201)
	saved := a.want("POST", composites, draft(v.ID), 201)
	doc := a.want("GET", "/api/v1/export", nil, 200)
	if ups := doc["upstreams"].([]any); len(ups) != 1 || ups[0].(map[string]any)["slug"] != "source" {
		t.Fatal(ups)
	}
	a.want("POST", "/api/v1/apply?prune=true&refreshTools=false", doc, 200)
	if !reflect.DeepEqual(saved, a.want("GET", composites+"/summary", nil, 200)) {
		t.Fatal("prune changed draft")
	}
}
