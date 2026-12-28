//go:build sqlbudget

package controlplane_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/controlplane"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Count completed PostgreSQL protocol cycles, including statement preparation.
// Never retain or print protocol contents. Pipelined cycles can share a network trip.
type protocolCounter struct{ cycles, commands atomic.Int64 }

func (c *protocolCounter) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("B\tReadyForQuery\t")) {
		c.cycles.Add(1)
	}
	if bytes.HasPrefix(p, []byte("B\tCommandComplete\t")) {
		c.commands.Add(1)
	}
	return len(p), nil
}

// Count frontend writes without inspecting their contents. A single write
// can flush several commands. This is independent of TCP segmentation.
type countedWriter struct {
	io.Writer
	writes *atomic.Int64
}

func (w countedWriter) Write(p []byte) (int, error) { w.writes.Add(1); return w.Writer.Write(p) }

func TestSQLBudget(t *testing.T) {
	var wire protocolCounter
	var writes atomic.Int64
	// Leave the fixture pool untraced so statistics queries do not count.
	a, _, _ := seedControlAudit(t, setup(t, func(s *controlplane.Server) {
		s.ManagementMCP = true
		cfg := s.Store.Pool.Config()
		build := cfg.ConnConfig.BuildFrontend
		cfg.ConnConfig.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend { return build(r, countedWriter{w, &writes}) }
		previous := cfg.AfterConnect
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			if previous != nil {
				if err := previous(ctx, conn); err != nil {
					return err
				}
			}
			conn.PgConn().Frontend().Trace(&wire, pgproto3.TracerOptions{SuppressTimestamps: true})
			return nil
		}
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		s.Store.Pool = pool
	}))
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
	type limits struct{ stats, commands, writes int64 }
	measure := func(name string, budget limits, run func(int)) {
		// Background audit work can add commands. Compare the quietest of five runs.
		passed := false
		for i := range 5 {
			n, b := count()
			initial := wire.commands.Load()
			start := writes.Load()
			before := wire.cycles.Load()
			run(i)
			commands := wire.commands.Load() - initial
			sent := writes.Load() - start
			cycles := wire.cycles.Load() - before
			if cycles <= 0 {
				t.Fatal("no protocol cycles recorded")
			}
			m, d := count()
			if m <= n || sent <= 0 || commands <= 0 {
				t.Fatal("invalid SQL or frontend write count")
			}
			passed = passed || (int64(m-n) <= budget.stats && commands <= budget.commands && sent <= budget.writes)
			t.Log(name, "pg_stat_statements", m-n, "completed commands", commands, "transaction commands", d-b, "protocol cycles", cycles, "frontend writes", sent)
		}
		if !passed {
			t.Errorf("%s never met all limits %+v", name, budget)
		}
	}
	role := assignmentRole(t, a, "budget-read", "upstreams.read")
	measure("create-token-with-role", limits{38, 38, 38}, func(i int) {
		a.expect(201, "POST", "/api/v1/admin-tokens", map[string]any{"slug": fmt.Sprintf("budget-%d", i), "scope": "read", "roleVersions": map[string]int{role: 1}, "assignments": []any{map[string]any{"roleIds": []string{role}, "scope": map[string]string{"kind": "tenant"}, "enabled": true}}})
	})
	for _, c := range []struct {
		method, path string
		body         any
		budget       limits
	}{
		{"GET", "admin-tokens", nil, limits{10, 10, 10}},
		{"GET", "admin-tokens/budget-0/assignments", nil, limits{8, 8, 8}},
		// Both pages need one journal query in addition to the shared request work.
		{"GET", "audit-events?limit=10", nil, limits{8, 8, 8}},
		{"GET", "audit-events?page=1&limit=50", nil, limits{11, 11, 11}},
		{"GET", "audit-events?page=1&limit=50&groupBy=operation", nil, limits{11, 11, 11}},
		{"GET", "audit-events?page=1&limit=50&groupBy=conversation", nil, limits{11, 11, 11}},
		{"GET", "audit-events?groupBy=conversation&limit=10", nil, limits{8, 8, 8}},
		{"POST", "tool-catalog/metadata-requirements", map[string]any{"tools": []map[string]string{{"upstream": "crm", "tool": "echo"}}}, limits{9, 9, 9}},
		{"GET", "virtual-servers/chat", nil, limits{10, 10, 10}},
		{"GET", "upstreams/crm", nil, limits{17, 19, 17}},
		{"GET", "me/permissions", nil, limits{5, 5, 5}},
		{"POST", "me/permissions/resolve", map[string]any{"resource": "upstreams", "targets": []string{"crm"}, "actions": []string{"read", "update", "delete"}}, limits{5, 5, 5}},
	} {
		measure(c.path, c.budget, func(int) { a.expect(200, c.method, "/api/v1/"+c.path, c.body) })
	}
	checks := make([]any, 64)
	for i := range checks {
		checks[i] = map[string]any{"method": "GET", "path": "/upstreams/crm"}
	}
	measure("configuration-access-64", limits{5, 5, 5}, func(int) { a.expect(200, "POST", "/api/v1/configuration-access", map[string]any{"checks": checks}) })
	if _, err := a.pool.Exec(ctx, `INSERT INTO upstream_tools(upstream_id,name) SELECT id,'tool'||n FROM upstreams CROSS JOIN generate_series(1,100) n WHERE slug='crm'`); err != nil {
		t.Fatal(err)
	}
	_, agent := a.expect(201, "POST", "/api/v1/admin-tokens", map[string]string{"slug": "budget-mcp", "scope": "admin"})
	h, _ := a.expect(200, "GET", "/api/v1/access/management-mcp", nil)
	if code, _, _ := a.do("PUT", "/api/v1/access/management-mcp", map[string]any{"grants": map[string][]string{"platform-administrator": {"diagnose"}}}, map[string]string{"If-Match": h.Get("ETag")}); code != 204 {
		t.Fatal(code)
	}
	for _, size := range []int{1, 10, 100} {
		measure(fmt.Sprintf("patch-%d", size), limits{32, 33, 30}, func(i int) {
			tools := make([]any, size)
			for j := range tools {
				tools[j] = map[string]string{"upstream": "crm", "tool": fmt.Sprintf("tool%d", j+1), "alias": fmt.Sprintf("alias%d_%d", i, j)}
			}
			_, out := a.expect(200, "PATCH", "/api/v1/virtual-servers/chat", map[string]any{"tools": tools})
			if len(out["tools"].([]any)) != size {
				t.Fatal("incorrect selection count")
			}
		})
		measure(fmt.Sprintf("management-diagnose-%d", size), limits{30, 30, 30}, func(int) {
			headers := map[string]string{"Authorization": "Bearer " + agent["token"].(string), "Mcp-Method": "tools/call", "Mcp-Name": "diagnose", "Mcp-Protocol-Version": "2026-07-28"}
			params := map[string]any{"name": "diagnose", "arguments": map[string]any{"problem": "configuration_issues", "target": map[string]string{"kind": "virtual_server", "slug": "chat"}}, "_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}
			code, _, v := a.do("POST", "/api/v1/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params}, headers)
			if code != 200 || v["result"] == nil || v["result"].(map[string]any)["structuredContent"] == nil {
				t.Fatal(code, v)
			}
		})
	}
}
