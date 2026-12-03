//go:build sqlbudget

package controlplane_test

import (
	"context"
	"fmt"
	"testing"
)

func TestSQLBudget(t *testing.T) {
	a, _, _ := controlAuditFixture(t)
	ctx := context.Background()
	if _, err := a.pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements"); err != nil {
		t.Fatal(err)
	}
	count := func() (int, int) {
		var n, b int
		err := a.pool.QueryRow(ctx, `SELECT coalesce(sum(calls),0),coalesce(sum(calls) filter(where query ~* '^(begin|commit|rollback)'),0) FROM pg_stat_statements WHERE dbid=(select oid from pg_database where datname=current_database()) AND query NOT LIKE '%pg_stat_statements%'`).Scan(&n, &b)
		if err != nil {
			t.Fatal(err)
		}
		return n, b
	}
	measure := func(name string, budget int, run func(int)) {
		// Background audit work can add commands. Compare the quietest of five runs.
		best := int(^uint(0) >> 1)
		for i := range 5 {
			n, b := count()
			run(i)
			m, d := count()
			best = min(best, m-n)
			t.Log(name, m-n, "including transaction commands", d-b)
		}
		if best <= 0 {
			t.Fatal("no SQL recorded")
		}
		if best > budget {
			t.Errorf("%s minimum %d exceeds budget %d", name, best, budget)
		}
	}
	for _, c := range []struct {
		method, path string
		body         any
		budget       int
	}{
		{"GET", "virtual-servers/chat", nil, 14},
		{"GET", "upstreams/crm", nil, 31},
		{"GET", "me/permissions", nil, 5},
		{"POST", "me/permissions/resolve", map[string]any{"resource": "upstreams", "targets": []string{"crm"}, "actions": []string{"read", "update", "delete"}}, 5},
	} {
		measure(c.path, c.budget, func(int) { a.expect(200, c.method, "/api/v1/"+c.path, c.body) })
	}
	checks := make([]any, 64)
	for i := range checks {
		checks[i] = map[string]any{"method": "GET", "path": "/upstreams/crm"}
	}
	measure("configuration-access-64", 5, func(int) { a.expect(200, "POST", "/api/v1/configuration-access", map[string]any{"checks": checks}) })
	if _, err := a.pool.Exec(ctx, `INSERT INTO upstream_tools(upstream_id,name) SELECT id,'tool'||n FROM upstreams CROSS JOIN generate_series(1,100) n WHERE slug='crm'`); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1, 10, 100} {
		measure(fmt.Sprintf("patch-%d", size), 65, func(i int) {
			tools := make([]any, size)
			for j := range tools {
				tools[j] = map[string]string{"upstream": "crm", "tool": fmt.Sprintf("tool%d", j+1), "alias": fmt.Sprintf("alias%d_%d", i, j)}
			}
			_, out := a.expect(200, "PATCH", "/api/v1/virtual-servers/chat", map[string]any{"tools": tools})
			if len(out["tools"].([]any)) != size {
				t.Fatal("incorrect selection count")
			}
		})
	}
}
