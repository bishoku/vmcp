package controlplane_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type catalogTrace struct{ reads atomic.Int64 }

func (c *catalogTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(d.SQL)), "SELECT") {
		c.reads.Add(1)
	}
	return ctx
}
func (*catalogTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestCompositeSnapshotPublication(t *testing.T) {
	a := setup(t)
	ctx := t.Context()
	compositeREST(a, "")
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	d := draft(v.ID)
	a.want("POST", composites, d, 201)
	path := "/api/v1/upstreams/summary"
	cfg := a.pool.Config()
	trace := &catalogTrace{}
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var prev *config.Snapshot
	load := func(ready func(composite.Ticket) bool, n int) *config.Snapshot {
		t.Helper()
		trace.reads.Store(0)
		s, err := store.LoadSnapshotForRuntime(ctx, pool, a.control.Store.Box, prev, ready)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(s.VirtualServers["vs"].Tools); got != n {
			t.Fatalf("tools %d want %d, blocked %v invalid %v", got, n, s.VirtualServers["vs"].Blocked, s.Publications.Invalid)
		}
		prev = s
		return s
	}
	load(nil, 0)
	base := trace.reads.Load()
	a.want("PATCH", path, map[string]any{"enabled": true}, 200)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "customer"}, {"upstream": "summary", "tool": "overview", "alias": "other"}}}, 201)
	pending := load(nil, 0)
	t.Logf("snapshot SELECTs disabled=%d enabled=%d", base, trace.reads.Load())
	if trace.reads.Load() != base+2 {
		t.Fatalf("snapshot reads %d base %d", trace.reads.Load(), base)
	}
	server := pending.VirtualServers["vs"]
	key := composite.PublicationKey{Server: server.AuditDomain.ResourceID, Exposed: "customer"}
	p := pending.Publications.Pending[key]
	dep := p.Dependencies["customer"]
	if len(pending.Publications.Pending) != 2 || p.Digest != v.Digest || p.Name != "account" || p.Input == nil || p.Output == nil || dep.Prepared == nil || !pending.Upstreams[dep.Target].RESTQuota.Valid() || len(pending.Publications.ByPlugin[v.ID]) != 2 || len(pending.Publications.ByOperation[dep.OperationKey]) != 1 {
		t.Fatalf("missing prepared plan, blocked %v invalid %v", server.Blocked, pending.Publications.Invalid)
	}
	ack := func(ticket composite.Ticket) bool { return ticket == p.Ticket }
	reads := trace.reads.Load()
	projected := pending.WithReadiness(ack)
	withdrawn := projected.WithReadiness(nil)
	if trace.reads.Load() != reads || len(projected.Publications.Active) != 1 || len(withdrawn.Publications.Active) != 0 || len(withdrawn.CompositeSources) != 0 || len(withdrawn.VirtualServers["vs"].Tools) != 0 || len(pending.VirtualServers["vs"].Tools) != 0 {
		t.Fatal("local readiness mutated or retained a publication")
	}
	one := load(ack, 1)
	if projected.VirtualServers["vs"].ListVersion("tool") != one.VirtualServers["vs"].ListVersion("tool") || withdrawn.VirtualServers["vs"].ListVersion("tool") != server.ListVersion("tool") {
		t.Fatal("local readiness differs from full snapshot")
	}
	listed, err := one.VirtualServers["vs"].ListedTools(0, 1)
	if err != nil || listed[0].Name != "customer" || len(listed[0].OutputSchema) == 0 {
		t.Fatal("prepared discovery", err)
	}
	if _, ok := one.VirtualServers["vs"].Lookup("other"); ok {
		t.Fatal("pending tool routable")
	}
	tool := one.VirtualServers["vs"].Tools[0]
	if tool.Tool.Name != "customer" || tool.UpstreamName != "account" || len(tool.Tool.OutputSchema) == 0 || one.Publications.Active[key].Ticket != p.Ticket {
		t.Fatal("alias, schema or active plan lost")
	}
	all := func(composite.Ticket) bool { return true }
	both := load(all, 2)
	if len(both.Publications.Active) != 2 || len(pending.Publications.Pending) != 2 || len(pending.VirtualServers["vs"].Tools) != 0 {
		t.Fatal("snapshot isolation")
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := a.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE virtual_servers SET tool_policy='{"tools":{"customer":"deny"}}' WHERE slug='vs'`)
	denied := load(all, 1)
	if denied.VirtualServers["vs"].Blocked["customer"] != "policy: deny" || len(denied.Publications.ByTool[p.ToolKey]) != 1 {
		t.Fatal("server policy or reverse lookup lost")
	}
	exec(`UPDATE virtual_servers SET tool_policy='{}' WHERE slug='vs'`)
	// A deny followed by reapproval cannot revive the previous pooled state,
	// even if reconciliation skipped the denied snapshot. The sibling stays live.
	restored := load(func(ticket composite.Ticket) bool {
		return both.Publications.Active[ticket.PublicationKey].Ticket == ticket
	}, 1)
	if restored.Publications.Pending[key].SinceRevision != restored.Revision || restored.VirtualServers["vs"].Tools[0].Tool.Name != "other" {
		t.Fatal("publication continuity after denial")
	}
	exec(`UPDATE virtual_servers SET auth_required=NOT auth_required WHERE slug='vs'`)
	changed := load(func(ticket composite.Ticket) bool {
		return restored.Publications.Active[ticket.PublicationKey].Ticket == ticket || restored.Publications.Pending[ticket.PublicationKey].Ticket == ticket
	}, 0)
	if len(changed.Publications.Pending) != 2 {
		t.Fatal("authentication change retained a receipt")
	}
	exec(`UPDATE virtual_servers SET pii_config='{"enabled":true,"maskArguments":true}' WHERE slug='vs'`)
	masked := load(func(ticket composite.Ticket) bool {
		return changed.Publications.Pending[ticket.PublicationKey].Ticket == ticket
	}, 0)
	if len(masked.Publications.Pending) != 2 {
		t.Fatal("masking change retained a receipt")
	}
	exec(`INSERT INTO tool_grants(virtual_server_id,upstream_id,tool_name,status) SELECT virtual_server_id,upstream_id,tool_name,'approved' FROM virtual_server_tools`)
	// Corrupt one pin at a time without changing the shared provider.
	for _, column := range []string{"public_digest", "internal_digest", "target_epoch", "target_version", "target_security_revision"} {
		value := "decode(repeat('00',32),'hex')"
		if column == "target_epoch" {
			value = "gen_random_uuid()"
		} else if strings.HasPrefix(column, "target_") {
			value = column + "+1"
		}
		exec("UPDATE composite_dependencies SET " + column + "=" + value + " WHERE tool='account'")
		partial := load(all, 1)
		if partial.VirtualServers["vs"].Tools[0].Tool.Name != "other" || partial.Publications.Invalid[p.ToolKey] == "" || len(partial.Publications.ByOperation[dep.OperationKey]) != 1 {
			t.Fatal("invalid binding affected sibling or lost reverse index", column)
		}
		h, _ := a.expect(200, "GET", composites+"/summary", nil)
		if code, _, out := a.do("PUT", composites+"/summary", d, map[string]string{"If-Match": h.Get("ETag")}); code != 200 {
			t.Fatal(code, out)
		}
	}
	var preserved bool
	if err := a.pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(status=CASE WHEN tool_name='account' THEN 'revoked' ELSE 'approved' END) FROM tool_grants`).Scan(&preserved); err != nil || !preserved {
		t.Fatal("grant isolation", err)
	}
	load(ack, 0)
	load(all, 2)
	exec("UPDATE plugin_versions SET enabled=false")
	load(all, 0)
	exec("UPDATE plugin_versions SET enabled=true,settings_revision=settings_revision+1")
	if load(ack, 0).Publications.Pending[key].SettingsRevision == p.SettingsRevision {
		t.Fatal("stale settings")
	}
	load(all, 2)
	extra := draft(v.ID)
	extra.Slug = "another"
	a.want("POST", composites, extra, 201)
	extraPath := "/api/v1/upstreams/another"
	a.want("PATCH", extraPath, map[string]any{"enabled": true}, 200)
	expanded := load(all, 2)
	if trace.reads.Load() != base+2 || len(expanded.Publications.ByPlugin[v.ID]) != 4 {
		t.Fatal("snapshot reads or reverse index scaled incorrectly")
	}
	a.want("PATCH", extraPath, map[string]any{"enabled": false}, 200)
	a.want("PATCH", path, map[string]any{"enabled": false}, 200)
	load(all, 0)
	if trace.reads.Load() != base {
		t.Fatal("disabled composite added snapshot reads")
	}
}

func TestCompositeSnapshotOwnerApprovalAndTransfer(t *testing.T) {
	a := setup(t)
	for _, team := range []string{"crm", "sales"} {
		a.want("POST", "/api/v1/teams", map[string]any{"slug": team, "name": team, "issuer": "https://idp.example", "group": team}, 200)
	}
	compositeREST(a, "crm")
	v := upload(t, a, token, tenantUpload, testPackage(t), 201)
	d := draft(v.ID)
	d.OwnerTeam = "crm"
	a.want("POST", composites, d, 201)
	a.want("PATCH", "/api/v1/upstreams/summary", map[string]any{"enabled": true}, 200)
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{{"upstream": "summary", "tool": "account", "alias": "customer"}}}, 201)
	check := func(want bool, reason string) {
		t.Helper()
		s, err := store.LoadSnapshotForRuntime(t.Context(), a.pool, a.control.Store.Box, nil, func(composite.Ticket) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		server := s.VirtualServers["vs"]
		if _, ok := server.Lookup("customer"); ok != want || server.Blocked["customer"] != reason {
			t.Fatalf("published=%v blocked=%v", ok, server.Blocked)
		}
	}
	check(false, "upstream owner approval required")
	a.want("POST", "/api/v1/tool-grants/bulk", map[string]any{"items": []any{map[string]any{"virtualServer": "vs", "upstream": "summary", "tool": "account", "status": "approved", "reason": "allow summary"}}}, 200)
	check(true, "")
	a.want("PATCH", "/api/v1/upstreams/source", map[string]any{"ownerTeam": "sales"}, 200)
	check(false, "composite dependency requires review")
	a.want("PATCH", "/api/v1/upstreams/source", map[string]any{"ownerTeam": "crm"}, 200)
	check(false, "composite dependency requires review")
}

func TestRESTReadOnlySnapshot(t *testing.T) {
	a := setup(t)
	compositeREST(a, "")
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "vs", "name": "VS", "tools": []map[string]string{
		{"upstream": "source", "tool": "first", "alias": "inherited"},
		{"upstream": "source", "tool": "unclassified", "alias": "denied"},
	}}, 201)
	if _, err := a.pool.Exec(t.Context(), `UPDATE virtual_servers SET tool_policy='{"default":"read_only"}' WHERE slug='vs'`); err != nil {
		t.Fatal(err)
	}
	s, err := store.LoadSnapshotForRuntime(t.Context(), a.pool, a.control.Store.Box, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := s.VirtualServers["vs"]
	if len(v.Tools) != 1 || v.Tools[0].Tool.Name != "inherited" || v.Blocked["denied"] == "" {
		t.Fatalf("unexpected REST classification: %v", v.Blocked)
	}
}
