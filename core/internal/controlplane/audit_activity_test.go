package controlplane_test

import (
	"context"
	"fmt"
	"testing"
)

func TestAuditActivityFilterKeepsLinkedAttemptsAndPagination(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	virtual := "10000000-0000-4000-8000-000000000001"
	control := "10000000-0000-4000-8000-000000000002"
	// Deliberately reuse the server, trace and request identities across origins.
	// Those fields must never turn administrative or system activity into MCP calls.
	rows := []struct{ scope, operation, parent, tool string }{
		{"virtual", virtual, "", "virtual-root"},
		{"upstream", "10000000-0000-4000-8000-000000000003", virtual, "virtual-child"},
		{"control", control, "", "control-root"},
		{"reads", "10000000-0000-4000-8000-000000000004", "", "control-read"},
		{"upstream", "10000000-0000-4000-8000-000000000005", control, "control-child"},
		{"system", "10000000-0000-4000-8000-000000000006", "", "system"},
		{"upstream", "10000000-0000-4000-8000-000000000007", "", "orphan-upstream"},
		{"", "10000000-0000-4000-8000-000000000008", "", "legacy"},
	}
	for _, row := range rows {
		_, err := a.pool.Exec(ctx, `INSERT INTO audit_events(scope,operation_id,parent_operation_id,virtual_server,method,tool,status,stage,trace_id,request_id) VALUES($1,$2::uuid,NULLIF($3,'')::uuid,'same-server','tools/call',$4,'ok','outcome','same-trace','20000000-0000-4000-8000-000000000001'::uuid)`, row.scope, row.operation, row.parent, row.tool)
		if err != nil {
			t.Fatal(err)
		}
	}
	for activity, want := range map[string][]string{
		"virtual":  {"virtual-child", "virtual-root"},
		"control":  {"control-child", "control-read", "control-root"},
		"system":   {"system"},
		"upstream": {"orphan-upstream", "control-child", "virtual-child"},
		"":         {"legacy", "orphan-upstream", "system", "control-child", "control-read", "control-root", "virtual-child", "virtual-root"},
	} {
		t.Run("activity="+activity, func(t *testing.T) {
			_, out := a.expect(200, "GET", "/api/v1/audit-events?activity="+activity+"&virtualServer=same-server", nil)
			items := out["items"].([]any)
			if len(items) != len(want) {
				t.Fatalf("wanted %v, got %v", want, items)
			}
			for i, tool := range want {
				if items[i].(map[string]any)["tool"] != tool {
					t.Fatalf("wanted %v, got %v", want, items)
				}
			}
		})
	}
	for _, tc := range []struct {
		query       string
		total, size int
	}{
		{"groupBy=operation&activity=virtual&page=1", 1, 2},
		{"groupBy=operation&activity=virtual&page=2", 1, 0},
		{"traceId=same-trace&method=tools%2Fcall&page=2", 8, 1},
		{"groupBy=operation&traceId=same-trace&page=1", 6, 1},
		{"upstream=missing&page=1", 0, 0},
	} {
		_, out := a.expect(200, "GET", "/api/v1/audit-events?limit=1&"+tc.query, nil)
		if fmt.Sprint(out["total"]) != fmt.Sprint(tc.total) || len(out["items"].([]any)) != tc.size || out["nextCursor"] != nil {
			t.Fatalf("%s: %v", tc.query, out)
		}
	}
	for _, q := range []string{"page=0", "page=1&cursor=1", "groupBy=operation&cursor=1", "eventId=invalid", "from=2026-10-01T00:00:00Z&to=2026-10-01T01:00:01Z", "from=2026-10-01T01:00:00Z&to=2026-10-01T00:00:00Z"} {
		a.expect(422, "GET", "/api/v1/audit-events?"+q, nil)
	}
	base := "/api/v1/audit-events?groupBy=operation&traceId=same-trace&limit=1"
	seen := map[string]bool{}
	url := base
	for page := 1; page <= 6; page++ {
		_, out := a.expect(200, "GET", url, nil)
		events := out["items"].([]any)
		if out["total"] != nil || len(events) == 0 || (out["nextCursor"] == nil) != (page == 6) {
			t.Fatalf("page %d: %v", page, out)
		}
		for _, item := range events {
			tool := item.(map[string]any)["tool"].(string)
			if seen[tool] {
				t.Fatalf("duplicate %s", tool)
			}
			seen[tool] = true
		}
		if seen["virtual-root"] != seen["virtual-child"] || seen["control-root"] != seen["control-child"] {
			t.Fatal("split operation")
		}
		url = fmt.Sprint(base, "&cursor=", out["nextCursor"])
	}
	if len(seen) != len(rows) {
		t.Fatal(seen)
	}
	_, first := a.expect(200, "GET", "/api/v1/audit-events?activity=virtual&limit=1", nil)
	_, second := a.expect(200, "GET", fmt.Sprint("/api/v1/audit-events?activity=virtual&limit=1&cursor=", first["nextCursor"]), nil)
	if first["items"].([]any)[0].(map[string]any)["tool"] != "virtual-child" || second["items"].([]any)[0].(map[string]any)["tool"] != "virtual-root" || second["nextCursor"] != nil {
		t.Fatalf("pagination split membership incorrectly: %v / %v", first, second)
	}
	_, filtered := a.expect(200, "GET", "/api/v1/audit-events?activity=virtual&tool=virtual-child&operationId="+virtual, nil)
	if len(filtered["items"].([]any)) != 1 {
		t.Fatalf("combined filters: %v", filtered)
	}
	a.expect(422, "GET", "/api/v1/audit-events?activity=unknown", nil)
	for _, tc := range []struct{ activity, parent, other string }{{"virtual", rows[1].operation, "control"}, {"control", rows[4].operation, "virtual"}} {
		if _, err := a.pool.Exec(ctx, `INSERT INTO audit_events(scope,operation_id,parent_operation_id,virtual_server,method,tool,status,stage,request_id) VALUES('upstream',gen_random_uuid(),$1::uuid,'same-server','GET',$2,'ok','outcome',gen_random_uuid())`, tc.parent, tc.activity+"-http"); err != nil {
			t.Fatal(err)
		}
		for activity, want := range map[string]int{tc.activity: 1, tc.other: 0} {
			out := a.want("GET", "/api/v1/audit-events?activity="+activity+"&tool="+tc.activity+"-http", nil, 200)
			if len(out["items"].([]any)) != want {
				t.Fatalf("nested attempt membership for %s: %v", activity, out)
			}
		}
	}
}

func TestOmniActivityIncludesOnlyExplicitDescendants(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	root := "30000000-0000-4000-8000-000000000001"
	rows := []struct{ scope, id, parent string }{
		{"omni", root, ""}, {"omni_diagnostics", "30000000-0000-4000-8000-000000000002", root}, {"virtual", "30000000-0000-4000-8000-000000000003", root},
		{"upstream", "30000000-0000-4000-8000-000000000004", "30000000-0000-4000-8000-000000000003"},
		{"virtual", "30000000-0000-4000-8000-000000000005", ""},
		{"upstream", "30000000-0000-4000-8000-000000000006", "30000000-0000-4000-8000-000000000004"},
	}
	for _, row := range rows {
		if _, err := a.pool.Exec(ctx, `INSERT INTO audit_events(scope,operation_id,parent_operation_id,virtual_server,method,status,stage,request_id)VALUES($1,$2::uuid,NULLIF($3,'')::uuid,'','tools/call','ok','outcome','30000000-0000-4000-8000-000000000001'::uuid)`, row.scope, row.id, row.parent); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/api/v1/audit-events?activity=omni", "/api/v1/audit-events?activity=omni&operationId=" + root} {
		result := a.want("GET", path, nil, 200)
		if len(result["items"].([]any)) != 5 {
			t.Fatalf("Omni descendants: %v", result)
		}
	}
}

func TestAuditCursorExpandsLargeOperationsAndPinsHeads(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	mustExec := func(query string) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO audit_events(virtual_server,method,status,operation_id,ts) VALUES
 ('demo','wide','ok','10000000-0000-4000-8000-000000000001',now()-interval '2 hours'),
 ('demo','wide','ok','10000000-0000-4000-8000-000000000002',now()),
 ('demo','wide','ok','10000000-0000-4000-8000-000000000003',now())`)
	mustExec(`INSERT INTO audit_events(virtual_server,method,status,operation_id,parent_operation_id)
 SELECT 'demo','wide','ok',gen_random_uuid(),'10000000-0000-4000-8000-000000000003' FROM generate_series(1,20)`)
	base := "/api/v1/audit-events?groupBy=operation&limit=1&method=wide"
	_, first := a.expect(200, "GET", base, nil)
	if len(first["items"].([]any)) != 21 || first["nextCursor"] == nil {
		t.Fatal(first)
	}
	mustExec(`INSERT INTO audit_events(virtual_server,method,status,operation_id) VALUES ('demo','wide','ok','10000000-0000-4000-8000-000000000002')`)
	_, second := a.expect(200, "GET", fmt.Sprint(base, "&cursor=", first["nextCursor"]), nil)
	if len(second["items"].([]any)) != 1 || second["nextCursor"] != nil {
		t.Fatal(second)
	}
	_, exact := a.expect(200, "GET", base+"&operationId=10000000-0000-4000-8000-000000000001", nil)
	if len(exact["items"].([]any)) != 1 {
		t.Fatal(exact)
	}
}
