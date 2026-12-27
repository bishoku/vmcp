package store

import (
	"context"
	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/jackc/pgx/v5"
	"slices"
)

type MCPSettings struct {
	Version int64               `json:"version"`
	Grants  map[string][]string `json:"grants"`
}

func (t *Tx) MCPSettings(ctx context.Context) (MCPSettings, error) {
	var v MCPSettings
	err := t.q.QueryRow(ctx, "SELECT version, grants FROM management_mcp_settings WHERE singleton").Scan(&v.Version, &v.Grants)
	return v, err
}

func (t *Tx) SetMCPSettings(ctx context.Context, v MCPSettings) error {
	if v.Grants == nil {
		return apierror.New(400, "invalid_grants", "Invalid grants", "grants required")
	}
	var ids []string
	for id, names := range v.Grants {
		if id != "platform-administrator" {
			ids = append(ids, id)
		}
		for i, name := range names {
			if (name != "search" && name != "inspect" && name != "diagnose") || slices.Contains(names[:i], name) {
				return apierror.New(400, "invalid_grants", "Invalid grants", "unknown or duplicate management tool")
			}
		}
	}
	var count int
	if err := t.q.QueryRow(ctx, "SELECT count(*) FROM authorization_roles WHERE id::text=ANY($1::text[])", ids).Scan(&count); err != nil {
		return err
	}
	if count != len(ids) {
		return apierror.New(400, "invalid_grants", "Invalid grants", "unknown role")
	}
	t.watch(ctx, "management-mcp", "settings")
	tag, err := t.q.Exec(ctx, "UPDATE management_mcp_settings SET grants=$1,version=version+1 WHERE singleton AND version=$2", v.Grants, v.Version)
	if err == nil && tag.RowsAffected() != 1 {
		return apierror.PreconditionFailed()
	}
	return err
}

// GrantEvents is intentionally narrower than ManagementHistory. Only a platform
// administrator can read past decisions, pinned to the current physical pair.
func (t *Tx) GrantEvents(ctx context.Context, server, upstream, tool string, offset, limit int) ([]ChangeEvent, error) {
	c, ok := configurationFrom(ctx)
	if !ok || !c.Operation.GlobalAdmin {
		return nil, apierror.Forbidden("platform admin required")
	}
	rows, err := t.q.Query(ctx, `SELECT changed_at,coalesce(changes->'status'->>'new',action)
 FROM management_changes WHERE resource_type='tool-grant' AND resource_id=(
 SELECT concat_ws('/',v.id,u.id,$3::text) FROM virtual_servers v JOIN upstreams u ON u.tenant_id=v.tenant_id WHERE v.slug=$1 AND u.slug=$2 AND v.tenant_id=`+tenantSQL+`)
 ORDER BY changed_at DESC,id DESC LIMIT $4 OFFSET $5`, server, upstream, tool, limit, offset)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChangeEvent, error) {
		var e ChangeEvent
		err := row.Scan(&e.At, &e.Action)
		return e, err
	})
}

type MCPFilter struct {
	Kind, Query, Slug, Tool, Server, Upstream, OwnerTeam, Project, Status string
	Enabled                                                               *bool
	Limit, Offset                                                         int
}

// MCPInventory applies the same role, ownership and epoch predicates as the
// configuration API before filtering or paging. Never select credentials.
func (t *Tx) MCPInventory(ctx context.Context, f MCPFilter) ([]map[string]any, error) {
	c, ok := configurationFrom(ctx)
	if !ok {
		return nil, apierror.Forbidden("configuration identity required")
	}
	var a queryArgs
	allowed := func(kind, alias, permission string) string {
		return a.configurationPermissionSQL(c.Policy, c.Who, permission, kind, alias)
	}
	owner := func() string { return "CASE WHEN " + allowed("team", "teams", "teams.read") + " THEN teams.slug END" }
	from, where, slug, name, desc, enabled, team, project, server, upstream, status := "", "", "NULL::text", "NULL::text", "NULL::text", "NULL::boolean", "NULL::text", "NULL::text", "NULL::text", "NULL::text", "NULL::text"
	switch f.Kind {
	case "team":
		from = "teams"
		where = allowed("team", "teams", "teams.read")
		slug = "teams.slug"
		name = "teams.name"
	case "project":
		from = "projects p LEFT JOIN teams ON teams.id=p.owner_team_id"
		where = allowed("project", "p", "projects.read")
		slug = "p.slug"
		name = "p.name"
		team = owner()
	case "virtual_server":
		from = "virtual_servers v JOIN projects p ON p.id=v.project_id LEFT JOIN teams ON teams.id=p.owner_team_id"
		where = "v.tenant_id=" + tenantSQL + " AND " + allowed("virtual_server", "v", "virtual_servers.read")
		slug = "v.slug"
		name = "v.name"
		desc = "v.description"
		enabled = "v.enabled"
		team = owner()
		project = "CASE WHEN " + allowed("project", "p", "projects.read") + " THEN p.slug END"
	case "upstream":
		from = "upstreams u LEFT JOIN teams ON teams.id=u.owner_team_id"
		where = "u.tenant_id=" + tenantSQL + " AND " + allowed("upstream", "u", "upstreams.read")
		slug = "u.slug"
		name = "u.name"
		desc = "u.description"
		enabled = "u.enabled"
		team = owner()
	case "catalog_tool":
		from = "upstream_tools t JOIN upstreams u ON u.id=t.upstream_id"
		where = "u.tenant_id=" + tenantSQL + " AND " + allowed("upstream", "u", "upstreams.catalog.read")
		upstream = "u.slug"
		name = "t.name"
		desc = "t.description"
	case "tool_approval":
		from = "tool_grants g JOIN virtual_servers v ON v.id=g.virtual_server_id JOIN upstreams u ON u.id=g.upstream_id"
		where = "v.tenant_id=" + tenantSQL + " AND u.tenant_id=v.tenant_id AND (" + allowed("upstream", "u", "tool_grants.read") + " OR " + allowed("virtual_server", "v", "tool_grants.read") + ")"
		server = "v.slug"
		upstream = "u.slug"
		name = "g.tool_name"
		status = "g.status"
	default:
		return nil, apierror.Forbidden("unknown inventory")
	}
	q := "WITH visible AS (SELECT " + slug + " AS slug," + name + " AS name,left(" + desc + ",500) AS description," + enabled + " AS enabled," + team + " AS owner," + project + " AS project," + server + " AS server," + upstream + " AS upstream," + status + " AS status FROM " + from + " WHERE " + where + ") " +
		`SELECT jsonb_strip_nulls(jsonb_build_object('target',jsonb_build_object('kind',` + a.bind(f.Kind) + `::text,'slug',slug,'virtualServer',server,'upstream',upstream,'tool',CASE WHEN upstream IS NOT NULL THEN name END),
 'name',NULLIF(left(name,256),''),'description',NULLIF(description,''),'enabled',enabled,'ownerTeam',owner,'project',project,'status',status)) FROM visible WHERE true`
	for _, v := range []struct{ key, value string }{{"slug", f.Slug}, {"name", f.Tool}, {"server", f.Server}, {"upstream", f.Upstream}, {"owner", f.OwnerTeam}, {"project", f.Project}, {"status", f.Status}} {
		if v.value != "" {
			q += " AND " + v.key + "=" + a.bind(v.value)
		}
	}
	if f.Enabled != nil {
		q += " AND enabled=" + a.bind(*f.Enabled)
	}
	if f.Query != "" {
		q += " AND strpos(lower(concat_ws(' ',slug,name,description,server,upstream)),lower(" + a.bind(f.Query) + "::text))>0"
	}
	q += " ORDER BY slug,server,upstream,name LIMIT " + a.bind(f.Limit+1) + " OFFSET " + a.bind(f.Offset)
	rows, err := t.q.Query(ctx, q, a...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[map[string]any])
}

func MCPPermission(ctx context.Context, permission string) bool {
	c, ok := configurationFrom(ctx)
	return ok && c.any(permission)
}

// Resolve all selected sources together, independent of the number of tools.
func (t *Tx) MCPSources(ctx context.Context, slugs []string) (map[string]map[string]bool, error) {
	c, ok := configurationFrom(ctx)
	if !ok {
		return nil, apierror.Forbidden("identity required")
	}
	resources, err := t.configurationResources(ctx, "upstream", slugs)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for slug, r := range resources {
		rights := map[string]bool{}
		for _, perm := range []string{"upstreams.read", "upstreams.catalog.read", "tool_grants.read"} {
			rights[perm] = c.require(perm, r) == nil
		}
		out[slug] = rights
	}
	return out, nil
}
