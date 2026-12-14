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
