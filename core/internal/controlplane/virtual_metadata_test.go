package controlplane_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
)

func internalMapping(name, header string) map[string]any {
	return map[string]any{"enabled": true, "namespaces": []any{map[string]any{"metaKey": "vmcp/internal", "fields": []any{map[string]any{"name": name, "header": header, "required": true}}}}}
}

func TestVirtualMetadataLifecycle(t *testing.T) {
	a := setup(t)
	const us = "/api/v1/upstreams"
	const vs = "/api/v1/virtual-servers"
	const bit = us + "/bitbucket"
	const first = vs + "/alpha"
	const second = vs + "/beta"
	provider := map[string]any{"slug": "bitbucket", "name": "Bitbucket", "kind": "rest", "url": "https://example.org", "rest": map[string]any{"operations": []any{map[string]any{"name": "read", "method": "GET", "path": "/", "enabled": true}}}}
	a.expect(201, "POST", us, provider)
	tools := []map[string]string{{"upstream": "bitbucket", "tool": "read"}}
	values := func(token string) map[string]map[string]string {
		return map[string]map[string]string{"bitbucket": {"pat": token}}
	}
	a.expect(201, "POST", vs, map[string]any{"slug": "alpha", "name": "A", "tools": tools, "upstreamMetadata": values("Bearer AAA")})
	a.expect(201, "POST", vs, map[string]any{"slug": "beta", "name": "B", "tools": tools})
	mapping := map[string]any{"callerContext": internalMapping("pat", "Authorization")}
	a.expect(422, "PATCH", bit, mapping)
	a.expect(422, "PATCH", second, map[string]any{"upstreamMetadata": values("invalid\r\nheader")})
	a.expect(422, "PATCH", second, map[string]any{"upstreamMetadata": map[string]any{"other": map[string]string{"pat": "test"}}})
	a.expect(200, "PATCH", second, map[string]any{"upstreamMetadata": values("Bearer BBB")})
	h, _ := a.expect(200, "PATCH", bit, mapping)
	a.expect(422, "PATCH", first, map[string]any{"upstreamMetadata": map[string]any{}})
	a.expect(200, "PATCH", first, map[string]any{"description": "preserve"})
	request := map[string]any{"operation": "read", "arguments": map[string]any{}}
	_, preview := a.expect(200, "POST", bit+"/rest/preview", request)
	data, _ := json.Marshal(preview)
	if strings.Contains(string(data), "AAA") || !strings.Contains(string(data), "virtual server: pat") {
		t.Fatal("unexpected preview")
	}
	if code, _, _ := a.do("POST", bit+"/rest/test", request, map[string]string{"If-Match": h.Get("ETag")}); code != 422 {
		t.Fatal("test without VS", code)
	}
	_, doc := a.expect(200, "GET", "/api/v1/export", nil)
	server := doc["virtualServers"].([]any)[0].(map[string]any)
	saved := server["upstreamMetadata"]
	server["upstreamMetadata"] = map[string]any{}
	a.expect(422, "POST", "/api/v1/apply?dryRun=true", doc)
	server["upstreamMetadata"] = saved
	a.expect(200, "POST", "/api/v1/apply?dryRun=true", doc)
	a.expect(200, "POST", "/api/v1/apply", doc)
	snap, err := store.LoadSnapshot(t.Context(), a.pool, a.control.Store.Box)
	if err != nil {
		t.Fatal(err)
	}
	for slug, want := range map[string]string{"alpha": "Bearer AAA", "beta": "Bearer BBB"} {
		v := snap.VirtualServers[slug]
		if len(v.Tools) != 1 || v.UpstreamMetadata[v.Tools[0].UpstreamID]["pat"] != want {
			t.Fatalf("wrong binding for %s", slug)
		}
	}
	a.expect(200, "PATCH", first, map[string]any{"enabled": false, "upstreamMetadata": map[string]any{}})
	a.expect(422, "PATCH", first, map[string]any{"enabled": true})
	a.expect(200, "PATCH", second, map[string]any{"tools": []any{}})
	_, updated := a.expect(200, "GET", second, nil)
	if updated["upstreamMetadata"] != nil {
		t.Fatal("unbound values survived")
	}
	a.expect(200, "PATCH", first, map[string]any{"upstreamMetadata": values("Bearer AAA")})
	a.expect(204, "DELETE", bit+"?force=true", nil)
	a.expect(201, "POST", us, provider)
	_, updated = a.expect(200, "GET", first, nil)
	if updated["upstreamMetadata"] != nil {
		t.Fatal("slug reuse inherited previous values")
	}
}

func TestVirtualMetadataCompositeActivation(t *testing.T) {
	a := setup(t)
	compositeREST(a, "")
	a.want("PATCH", "/api/v1/upstreams/source", map[string]any{"callerContext": internalMapping("channelCode", "X-Channel")}, 200)
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	a.want("POST", composites, draft(v.ID), 201)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{{"upstream": "summary", "tool": "account"}}}, 201)
	path := "/api/v1/upstreams/summary"
	a.want("PATCH", path, map[string]bool{"enabled": true}, 422)
	a.want("PATCH", "/api/v1/virtual-servers/vs", map[string]any{"upstreamMetadata": map[string]any{"source": map[string]string{"channelCode": "APP"}}}, 200)
	a.want("PATCH", path, map[string]bool{"enabled": true}, 200)
}

func TestSharedMetadataRequirements(t *testing.T) {
	a, team, _ := controlAuditFixture(t)
	compositeREST(a, "")
	a.want("PATCH", "/api/v1/upstreams/source", map[string]any{"callerContext": internalMapping("channel", "X-Private")}, 200)
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	a.want("POST", composites, draft(v.ID), 201)
	const path = "/api/v1/tool-catalog/metadata-requirements"
	reader, id := payloadReader(t, a)
	headers := map[string]string{"Authorization": "Bearer " + reader}
	composite := map[string]string{"upstream": "summary", "tool": "account"}
	direct := map[string]string{"upstream": "source", "tool": "first"}
	check := func(code int, want string, pairs ...map[string]string) {
		t.Helper()
		status, _, out := a.do("POST", path, map[string]any{"tools": pairs}, headers)
		b, _ := json.Marshal(out["items"])
		if status != code || (code == 200 && string(b) != want) {
			t.Fatalf("status %d, response %v", status, out)
		}
	}
	check(403, "", direct)
	assignDefaultRole(t, a, id, "virtual-server-manager", "team", team)
	if status, _, _ := a.do("GET", "/api/v1/upstreams/source", nil, headers); status != 403 {
		t.Fatal(status)
	}
	check(200, "[]", composite)
	a.want("PATCH", "/api/v1/upstreams/summary", map[string]any{"enabled": true}, 200)
	const expected = `[{"fields":[{"name":"channel","required":true}],"target":"source"}]`
	check(200, expected, composite)
	check(200, expected, direct, composite, direct)
	check(200, "[]", map[string]string{"upstream": "summary", "tool": "unknown"}, map[string]string{"upstream": "source", "tool": "missing"})
	check(422, "")
	check(422, "", make([]map[string]string, 501)...)
}

func TestManualMetadataSurvivesCompositeSelection(t *testing.T) {
	a := setup(t)
	compositeREST(a, "")
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	a.want("POST", composites, draft(v.ID), 201)
	a.want("PATCH", "/api/v1/upstreams/summary", map[string]bool{"enabled": true}, 200)
	tools := []map[string]string{{"upstream": "source", "tool": "first"}, {"upstream": "summary", "tool": "account"}}
	const path = "/api/v1/virtual-servers"
	a.expect(201, "POST", path, map[string]any{"name": "Demo", "slug": "demo", "tools": tools, "upstreamMetadata": map[string]map[string]string{"source": {"channel": "MOBILE"}}})
	_, updated := a.expect(200, "PATCH", path+"/demo", map[string]any{"tools": tools[1:]})
	got, err := json.Marshal(updated["upstreamMetadata"])
	if err != nil || string(got) != `{"source":{"channel":"MOBILE"}}` {
		t.Fatalf("manual metadata changed: %s, %v", got, err)
	}
}
