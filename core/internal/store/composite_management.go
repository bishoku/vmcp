package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/policy"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

// Only the platform admin plugin inventory requests the tenant-wide impact list.
type PluginUse struct {
	PluginID string `json:"pluginId"`
	Upstream string `json:"upstream"`
	Tool     string `json:"tool"`
	Enabled  bool   `json:"enabled"`
	Server   string `json:"server,omitempty"`
	Exposed  string `json:"exposed,omitempty"`
}

func (t *Tx) PluginUses(ctx context.Context) ([]PluginUse, error) {
	c, ok := configurationFrom(ctx)
	if !ok || !c.Operation.GlobalAdmin {
		return nil, apierror.Forbidden("platform admin required")
	}
	rows, err := t.q.Query(ctx, `SELECT DISTINCT b.plugin_id::text,u.slug,e.tool,u.enabled,coalesce(v.slug,''),coalesce(s.alias,'')
 FROM composite_bindings b JOIN upstreams u ON u.id=b.upstream_id
 JOIN composite_dependencies e ON e.upstream_id=u.id
 LEFT JOIN virtual_server_tools s ON s.upstream_id=u.id AND s.tool_name=e.tool
 LEFT JOIN virtual_servers v ON v.id=s.virtual_server_id AND v.tenant_id=u.tenant_id
 WHERE u.tenant_id=`+tenantSQL+` ORDER BY 2,3,5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PluginUse{}
	for rows.Next() {
		var x PluginUse
		var alias string
		if err := rows.Scan(&x.PluginID, &x.Upstream, &x.Tool, &x.Enabled, &x.Server, &alias); err != nil {
			return nil, err
		}
		if x.Server != "" {
			x.Exposed = config.ExposedName(x.Upstream, x.Tool, alias)
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

type CompositeTargetOption struct {
	Upstream   string   `json:"upstream"`
	Operations []string `json:"operations"`
}

func (t *Tx) CompositeTargetOptions(ctx context.Context, slug, team string) ([]CompositeTargetOption, error) {
	var owner string
	if slug != "" {
		r, ok, err := t.configurationResource(ctx, "upstream", slug)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, apierror.NotFound("upstream", slug)
		}
		owner = r.OwnerTeam
	} else {
		id, err := t.compositeOwner(ctx, team)
		if err != nil {
			return nil, err
		}
		owner = id
	}
	security, err := t.InvocationSecurity(ctx)
	if err != nil {
		return nil, err
	}
	contracts, err := t.reviewContracts(ctx, owner, nil, security)
	if err != nil {
		return nil, err
	}
	out := []CompositeTargetOption{}
	for name, provider := range contracts {
		ops := provider.operations
		names := make([]string, 0, len(ops))
		for op := range ops {
			names = append(names, op)
		}
		slices.Sort(names)
		if len(names) > 0 {
			out = append(out, CompositeTargetOption{name, names})
		}
	}
	slices.SortFunc(out, func(a, b CompositeTargetOption) int { return strings.Compare(a.Upstream, b.Upstream) })
	return out, nil
}

type reviewedProvider struct {
	id         string
	version    int64
	operations map[string]restapi.DependencyContract
}

// A nil selection lists editor choices. Reviewing existing bindings requires read
// and catalog access, but never grants authority to create a cross-team binding.
func (t *Tx) reviewContracts(ctx context.Context, owner string, selection map[string]map[string]bool, security invocation.Settings) (map[string]reviewedProvider, error) {
	c, ok := configurationFrom(ctx)
	if !ok {
		return nil, apierror.Forbidden("configuration access required")
	}
	var names []string
	if selection != nil {
		names = slices.Collect(maps.Keys(selection))
		if len(names) == 0 {
			return nil, nil
		}
	}
	args := queryArgs{owner, names, selection != nil || ConfigurationAllowsTenant(ctx, "upstreams.connection.update")}
	read := args.configurationPermissionSQL(c.Policy, c.Who, "upstreams.read", "upstream", "u")
	catalog := args.configurationPermissionSQL(c.Policy, c.Who, "upstreams.catalog.read", "upstream", "u")
	rows, err := t.q.Query(ctx, `SELECT u.id::text,u.version,u.slug,u.url,u.encrypted_rest_config,u.encrypted_headers FROM upstreams u
 WHERE u.tenant_id=`+tenantSQL+` AND u.enabled AND u.kind='rest'
 AND (($1::text='' AND ($3 OR u.owner_team_id IS NULL)) OR u.owner_team_id::text=$1)
 AND ($2::text[] IS NULL OR u.slug=ANY($2)) AND (`+read+`) AND (`+catalog+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]reviewedProvider{}
	for rows.Next() {
		var u config.Upstream
		var version int64
		var enc, headers []byte
		if err := rows.Scan(&u.ID, &version, &u.Slug, &u.URL, &enc, &headers); err != nil {
			return nil, err
		}
		raw, err := t.box.OpenBound(enc, u.ID, "upstream.rest_config")
		if err != nil {
			return nil, err
		}
		if len(headers) > 0 {
			u.Headers, err = t.box.OpenHeadersBound(headers, u.ID)
			if err != nil {
				return nil, err
			}
		}
		if err := prepareREST(&u, string(raw), nil); err != nil {
			return nil, err
		}
		ops := map[string]restapi.DependencyContract{}
		for name, op := range u.REST.Operations {
			if selection != nil && !selection[u.Slug][name] {
				continue
			}
			plan, err := security.Plan(u.ID, name)
			if err != nil || !composite.Allowed(op, plan) {
				continue
			}
			dep, err := u.REST.PrepareDependency(name)
			if err == nil {
				ops[name] = dep.Contract
			}
		}
		out[u.Slug] = reviewedProvider{u.ID, version, ops}
	}
	return out, rows.Err()
}

type CompositeIssue struct {
	Tool       string `json:"tool"`
	Dependency string `json:"dependency"`
	Reason     string `json:"reason"`
}
type CompositeSelection struct {
	Tool    string `json:"tool"`
	Server  string `json:"server"`
	Exposed string `json:"exposed"`
	Status  string `json:"status"`
}
type reviewedEdge struct {
	tool                           string
	binding                        CompositeBinding
	epoch, reason, public, private string
}

func (e reviewedEdge) issue(contract restapi.DependencyContract, available bool) string {
	if e.reason != "" {
		return e.reason
	}
	if !available {
		return "Operation is missing or no longer eligible"
	}
	private := contract.InternalDigest()
	if hex.EncodeToString(contract.Public[:]) != e.public || hex.EncodeToString(private[:]) != e.private {
		return "Operation contract changed"
	}
	return ""
}

// These are configuration decisions only. A control plane cannot attest to pod readiness.
func (t *Tx) reviewSelections(ctx context.Context, id, owner string, d *CompositeDraft, security invocation.Settings) error {
	blocked := map[string]bool{}
	for _, i := range d.Issues {
		blocked[i.Tool] = true
	}
	args := queryArgs{id}
	c, ok := configurationFrom(ctx)
	if !ok {
		return apierror.Forbidden("configuration access required")
	}
	visible := args.configurationPermissionSQL(c.Policy, c.Who, "virtual_servers.read", "virtual_server", "v")
	rows, err := t.q.Query(ctx, `SELECT v.slug,v.enabled,v.tool_policy,coalesce(p.owner_team_id::text,''),s.tool_name,coalesce(s.alias,''),coalesce(g.status,''),ut.name IS NULL
 FROM virtual_server_tools s JOIN virtual_servers v ON v.id=s.virtual_server_id JOIN projects p ON p.id=v.project_id
 LEFT JOIN upstream_tools ut ON ut.upstream_id=s.upstream_id AND ut.name=s.tool_name
 LEFT JOIN tool_grants g ON g.virtual_server_id=v.id AND g.upstream_id=s.upstream_id AND g.tool_name=s.tool_name
 WHERE s.upstream_id=$1 AND v.tenant_id=`+tenantSQL+` AND (`+visible+`) ORDER BY v.slug,s.position`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var x CompositeSelection
		var enabled, missing bool
		var team, alias, grant string
		var raw []byte
		if err := rows.Scan(&x.Server, &enabled, &raw, &team, &x.Tool, &alias, &grant, &missing); err != nil {
			return err
		}
		var pol policy.Config
		if err := json.Unmarshal(raw, &pol); err != nil {
			return err
		}
		x.Exposed = config.ExposedName(d.Definition.Slug, x.Tool, alias)
		plan, err := security.Plan(id, x.Tool)
		if err != nil {
			return err
		}
		allowed, reason := pol.Decide(x.Exposed, plan.Rule.ReadOnly)
		switch {
		case missing:
			x.Status = "Tool removed from definition"
		case !d.Enabled:
			x.Status = "Composite disabled"
		case !enabled:
			x.Status = "Virtual server disabled"
		case !allowed:
			x.Status = reason
		case !ownerAllowsTool(owner, team, grant):
			x.Status = "Upstream owner approval required"
		case !d.PluginEligible:
			x.Status = "Plugin disabled or outside scope"
		case blocked[x.Tool]:
			x.Status = "Review dependencies"
		default:
			x.Status = "Configured · check gateway readiness"
		}
		d.Selections = append(d.Selections, x)
	}
	return rows.Err()
}

// Show only the edge from this provider. Do not enumerate sibling dependencies
// or consumers whose connection configuration is outside the reader's scope.
type ProviderUse struct {
	Upstream  string `json:"upstream"`
	Tool      string `json:"tool"`
	Operation string `json:"operation"`
}

func (t *Tx) providerUses(ctx context.Context, id string) ([]ProviderUse, error) {
	c, ok := configurationFrom(ctx)
	if !ok {
		return nil, nil
	}
	args := queryArgs{id}
	read := args.configurationPermissionSQL(c.Policy, c.Who, "upstreams.read", "upstream", "u")
	edit := args.configurationPermissionSQL(c.Policy, c.Who, "upstreams.connection.update", "upstream", "u")
	catalog := args.configurationPermissionSQL(c.Policy, c.Who, "upstreams.catalog.read", "upstream", "u")
	rows, err := t.q.Query(ctx, `SELECT DISTINCT u.slug,e.tool,e.operation FROM composite_dependencies e JOIN upstreams u ON u.id=e.upstream_id
 WHERE e.target_id=$1 AND u.tenant_id=`+tenantSQL+` AND (`+read+`) AND (`+edit+`)
 AND EXISTS(SELECT FROM upstreams u WHERE u.id=$1 AND (`+catalog+`)) ORDER BY 1,2,3`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var uses []ProviderUse
	for rows.Next() {
		var x ProviderUse
		if err := rows.Scan(&x.Upstream, &x.Tool, &x.Operation); err != nil {
			return nil, err
		}
		uses = append(uses, x)
	}
	return uses, rows.Err()
}
