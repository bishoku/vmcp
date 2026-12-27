package controlplane_test

import (
	"context"
	"github.com/bishoku/vmcp/core/internal/controlplane"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"strings"
	"testing"
	"time"
)

func TestManagementMCP(t *testing.T) {
	type M = map[string]any
	a := setup(t, func(s *controlplane.Server) { s.ManagementMCP = true })
	t.Setenv("VMCP_MCP_20260728", "0")
	a.expect(200, "POST", "/api/v1/teams", M{"slug": "owners", "name": "Owners", "issuer": "https://idp.example", "group": "internal-group"})
	a.expect(200, "POST", "/api/v1/projects", M{"slug": "chat", "name": "Chat", "ownerTeam": "owners"})
	for _, slug := range []string{"crm", "other"} {
		a.expect(201, "POST", "/api/v1/upstreams", M{"slug": slug, "name": slug, "url": a.fixture.URL, "headers": M{"Authorization": "Bearer up-secret"}})
	}
	a.expect(200, "POST", "/api/v1/upstreams/crm/refresh-tools", nil)
	a.expect(201, "POST", "/api/v1/virtual-servers", M{"slug": "consumer", "name": "Consumer", "project": "chat", "tools": []M{{"upstream": "crm", "tool": "echo", "alias": "repeat"}}})
	a.expect(200, "POST", "/api/v1/tool-grants/bulk", M{"items": []M{{"virtualServer": "consumer", "upstream": "crm", "tool": "echo", "status": "pending", "reason": "private reason"}}})
	_, admin := a.expect(201, "POST", "/api/v1/admin-tokens", M{"slug": "agent", "scope": "admin"})
	bearer := admin["token"].(string)
	rpc := func(want int, method string, params M) M {
		t.Helper()
		headers := map[string]string{"Authorization": "Bearer " + bearer, "MCP-Method": method, "MCP-Protocol-Version": mcp.ProtocolVersion20260728}
		for _, key := range []string{"name", "uri"} {
			if v, ok := params[key].(string); ok {
				headers["MCP-Name"] = mcp.RoutingValue(v)
			}
		}
		params["_meta"] = M{"io.modelcontextprotocol/protocolVersion": mcp.ProtocolVersion20260728, "io.modelcontextprotocol/clientCapabilities": M{}}
		code, _, out := a.do("POST", "/api/v1/mcp", M{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, headers)
		if code != want || strings.Contains(toJSON(out), "up-secret") {
			t.Fatalf("%s %d %v", method, code, out)
		}
		if want != 200 {
			return nil
		}
		if e, ok := out["error"].(M); ok {
			return e
		}
		return out["result"].(M)
	}
	a.expect(401, "POST", "/api/v1/mcp", M{})
	rpc(403, "tools/list", M{})
	revision := func() int64 {
		var rev int64
		if err := a.pool.QueryRow(context.Background(), "SELECT revision FROM config_revision").Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	settings := func(grants M) {
		t.Helper()
		before := revision()
		path := "/api/v1/access/management-mcp"
		h, _ := a.expect(200, "GET", path, nil)
		code, _, out := a.do("PUT", path, M{"grants": grants}, map[string]string{"If-Match": h.Get("ETag")})
		if code != 204 || revision() != before {
			t.Fatalf("matrix %d %v", code, out)
		}
	}
	settings(M{"platform-administrator": []string{"search", "inspect", "diagnose"}})
	for _, method := range []string{"server/discover", "tools/list", "resources/list", "resources/templates/list", "prompts/list"} {
		if v := rpc(200, method, M{}); v["resultType"] != "complete" {
			t.Fatal(method, v)
		}
	}
	tool := func(name string, args M) M {
		t.Helper()
		res := rpc(200, "tools/call", M{"name": name, "arguments": args})
		if res["structuredContent"] == nil {
			t.Fatal(name, args, res)
		}
		return res["structuredContent"].(M)
	}
	a.control.Store.ChangeManagement = true
	code, _, change := a.do("PATCH", "/api/v1/upstreams/crm", M{"name": "Proposed"}, map[string]string{"X-VMCP-Apply-At": time.Now().Add(time.Hour).Format(time.RFC3339), "X-VMCP-Change-Reason": "dGVzdA=="})
	if code != 202 {
		t.Fatal(code, change)
	}
	a.control.Store.ChangeManagement = false
	before := revision()
	page := tool("search", M{"kind": "upstream", "limit": 1})
	next := tool("search", M{"kind": "upstream", "limit": 1, "cursor": page["nextCursor"]})
	if len(next["items"].([]any)) != 1 || next["nextCursor"] != nil {
		t.Fatal(page, next)
	}
	for _, kind := range []string{"upstream", "virtual_server", "team", "project", "catalog_tool", "tool_approval", "change_request"} {
		for _, entry := range tool("search", M{"kind": kind})["items"].([]any) {
			target := entry.(M)["target"]
			if kind == "tool_approval" || kind == "change_request" {
				history := tool("inspect", M{"target": target, "view": "history"})
				if len(history["data"].(M)["items"].([]any)) == 0 || strings.Contains(toJSON(history), "private reason") {
					t.Fatal(history)
				}
			}
			summary := tool("inspect", M{"target": target})
			for _, view := range summary["availableViews"].([]any) {
				tool("inspect", M{"target": target, "view": view, "detail": "detailed"})
			}
		}
	}
	vs := M{"kind": "virtual_server", "slug": "consumer"}
	for _, problem := range []string{"approval_status", "tool_not_available"} {
		tool("diagnose", M{"problem": problem, "target": vs, "tool": "repeat"})
	}
	if v := tool("diagnose", M{"problem": "tool_not_available", "target": vs, "tool": "echo"}); !strings.Contains(toJSON(v), "TOOL_NOT_SELECTED") {
		t.Fatal(v)
	}
	tool("diagnose", M{"target": vs, "problem": "configuration_issues"})
	if rpc(200, "prompts/get", M{"name": "assess_impact", "arguments": M{"upstream": "crm"}})["messages"] == nil {
		t.Fatal("prompt")
	}
	uri := "vmcp://definitions/upstream/crm"
	if rpc(200, "resources/read", M{"uri": uri})["contents"] == nil {
		t.Fatal("resource")
	}
	if revision() != before {
		t.Fatal("runtime configuration changed")
	}
	if rpc(200, "tools/call", M{"name": "inspect", "arguments": M{"target": vs, "refresh": true}})["code"] != float64(-32602) {
		t.Fatal("unexpected write parameter")
	}
	var grants []M
	versions := map[string]int{}
	matrix := M{}
	for _, slug := range []string{"crm", "other"} {
		var id string
		if err := a.pool.QueryRow(context.Background(), "SELECT id::text FROM upstreams WHERE slug=$1", slug).Scan(&id); err != nil {
			t.Fatal(err)
		}
		role := assignmentRole(t, a, slug, "upstreams.read")
		grants = append(grants, M{"roleIds": []string{role}, "scope": M{"kind": "upstream", "id": id}, "enabled": true})
		versions[role] = 1
		if slug == "crm" {
			matrix[role] = []string{"search", "inspect"}
		}
	}
	_, reader := a.expect(201, "POST", "/api/v1/admin-tokens", M{"slug": "reader", "scope": "read", "assignments": grants, "roleVersions": versions})
	bearer = reader["token"].(string)
	settings(matrix)
	if v := tool("search", M{"kind": "upstream"}); len(v["items"].([]any)) != 1 || strings.Contains(toJSON(v), "other") {
		t.Fatal(v)
	}
	for _, slug := range []string{"other", "absent"} {
		if v := rpc(200, "tools/call", M{"name": "inspect", "arguments": M{"target": M{"kind": "upstream", "slug": slug}}}); v["isError"] != true {
			t.Fatal(v)
		}
	}
	if v := rpc(200, "tools/call", M{"name": "diagnose", "arguments": M{}}); v["code"] != float64(-32602) {
		t.Fatal(v)
	}
	if rpc(200, "resources/read", M{"uri": "vmcp://definitions/upstream/other"})["code"] != float64(-32602) {
		t.Fatal("resource escaped scope")
	}
	if rpc(200, "prompts/get", M{"name": "assess_impact", "arguments": M{"upstream": "other"}})["code"] != float64(-32602) {
		t.Fatal("prompt escaped scope")
	}
	settings(M{})
	var count int
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM management_changes WHERE resource_type='management-mcp'").Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
	rpc(403, "resources/read", M{"uri": uri})
	a.expect(201, "POST", "/api/v1/virtual-servers", M{"slug": "hidden", "name": "Hidden"})
	role := assignmentRole(t, a, "servers", "virtual_servers.read")
	settings(M{role: []string{"inspect", "diagnose", "search"}})
	for _, kind := range []string{"tenant", "team", "project", "virtual_server"} {
		scope := M{"kind": kind}
		if kind != "tenant" {
			var id string
			query := map[string]string{"team": "SELECT id::text FROM teams WHERE slug='owners'", "project": "SELECT id::text FROM projects WHERE slug='chat'", "virtual_server": "SELECT id::text FROM virtual_servers WHERE slug='consumer'"}[kind]
			if err := a.pool.QueryRow(context.Background(), query).Scan(&id); err != nil {
				t.Fatal(err)
			}
			scope["id"] = id
		}
		slug := "test-" + strings.ReplaceAll(kind, "_", "-")
		_, tok := a.expect(201, "POST", "/api/v1/admin-tokens", M{"slug": slug, "scope": "read", "assignments": []M{{"roleIds": []string{role}, "enabled": true, "scope": scope}}, "roleVersions": M{role: 1}})
		bearer = tok["token"].(string)
		results := tool("search", M{"kind": "virtual_server"})
		if strings.Contains(toJSON(results), "hidden") != (kind == "tenant") {
			t.Fatal(kind, results)
		}
		summary := tool("inspect", M{"target": vs})
		if strings.Contains(toJSON(summary), "owners") || strings.Contains(toJSON(summary), "dependencies") {
			t.Fatal(kind, summary)
		}
		d := tool("diagnose", M{"target": vs, "problem": "tool_not_available", "tool": "repeat"})
		if d["status"] != "inconclusive" || len(d["findings"].([]any)) != 0 {
			t.Fatal(kind, d)
		}
		a.expect(200, "POST", "/api/v1/admin-tokens/"+slug+"/revoke", nil)
		rpc(401, "tools/list", M{})
	}
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_events WHERE action='POST /api/v1/mcp' AND target LIKE 'tools/call/%' AND payload_stored_bytes=0").Scan(&count); err != nil || count == 0 {
		t.Fatal(count, err)
	}
}
