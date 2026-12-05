package store

import (
	"bytes"
	"context"
	"slices"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/toolschema"
	"github.com/jackc/pgx/v5"
)

type candidate struct {
	plan     composite.Plan
	tool     toolschema.PluginTool
	eligible bool
}
type candidates map[composite.ToolKey]*candidate

// Read metadata once per enabled parent. Artifact loading belongs to worker
// preparation outside the repeatable-read transaction.
func loadCompositePlans(ctx context.Context, tx pgx.Tx, s *config.Snapshot) (candidates, error) {
	c := &s.Publications
	c.Active = make(map[composite.PublicationKey]composite.Plan)
	c.Pending = make(map[composite.PublicationKey]composite.Plan)
	c.Invalid = make(map[composite.ToolKey]string)
	c.ByTool = make(map[composite.ToolKey][]composite.PublicationKey)
	c.ByOperation = make(map[composite.OperationKey][]composite.ToolKey)
	c.ByPlugin = make(map[string][]composite.ToolKey)
	s.CompositeSources = make(map[string]composite.Source)
	plans := candidates{}
	rows, err := tx.Query(ctx, `SELECT u.id::text,coalesce(u.owner_team_id::text,''),u.version,p.id::text,encode(p.digest,'hex'),p.settings_revision,p.settings,p.scope,coalesce(p.team_id::text,''),p.source_check,p.min_pages,p.tools,coalesce((`+eligiblePlugin+`),false)
 FROM upstreams u JOIN composite_bindings b ON b.upstream_id=u.id
 JOIN plugin_versions p ON p.id=b.plugin_id AND p.digest=b.digest AND p.tenant_id=u.tenant_id
 WHERE u.enabled AND u.kind='composite_rest' AND u.tenant_id=`+tenantSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ticket composite.Ticket
		var cfg plugins.Configuration
		var profile, owner string
		var pages uint32
		var tools []toolschema.PluginTool
		var eligible bool
		if err := rows.Scan(&ticket.Parent, &owner, &ticket.ParentVersion, &ticket.PluginID, &ticket.Digest, &ticket.SettingsRevision, &cfg.Settings, &cfg.Scope, &cfg.Team, &profile, &pages, &tools, &eligible); err != nil {
			return nil, err
		}
		ticket.Revision = s.Revision
		ticket.ParentEpoch = s.Upstreams[ticket.Parent].AuditDomain.EpochID
		eligible = eligible && owner == s.Upstreams[ticket.Parent].AuditDomain.OwnerTeamID && cfg.Validate(profile, pages) == nil
		for _, tool := range tools {
			ticket.Name = tool.Name
			if old := plans[ticket.ToolKey]; old != nil {
				old.eligible = false
				continue
			}
			plans[ticket.ToolKey] = &candidate{tool: tool, eligible: eligible, plan: composite.Plan{Ticket: ticket, Settings: cfg.Settings, Dependencies: map[string]composite.Dependency{}}}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := plans.bind(ctx, tx, s); err != nil {
		return nil, err
	}
	return plans, nil
}

func (plans candidates) bind(ctx context.Context, tx pgx.Tx, s *config.Snapshot) error {
	rows, err := tx.Query(ctx, `SELECT e.upstream_id::text,e.tool,e.dependency,e.target_id::text,e.operation,e.target_epoch::text,e.target_version,e.target_security_revision,e.public_digest,e.internal_digest,
 t.version=e.target_version AND t.invocation_security_revision=e.target_security_revision
 FROM composite_dependencies e JOIN upstreams u ON u.id=e.upstream_id
 JOIN upstreams t ON t.id=e.target_id
 WHERE u.enabled AND u.kind='composite_rest' AND u.tenant_id=`+tenantSQL+`
 ORDER BY e.upstream_id,e.tool,e.dependency`)
	if err != nil {
		return err
	}
	defer rows.Close()
	c := &s.Publications
	prepared := map[composite.OperationKey]*restapi.PreparedDependency{}
	seen := map[composite.ToolKey]bool{}
	for rows.Next() {
		var k composite.ToolKey
		var d composite.Dependency
		var name string
		var public, private []byte
		var current bool
		if err := rows.Scan(&k.Parent, &k.Name, &name, &d.Target, &d.Name, &d.Epoch, &d.Version, &d.SecurityRevision, &public, &private, &current); err != nil {
			return err
		}
		refs := c.ByOperation[d.OperationKey]
		if len(refs) == 0 || refs[len(refs)-1] != k {
			c.ByOperation[d.OperationKey] = append(refs, k)
		}
		p := plans[k]
		if p == nil {
			c.Invalid[k] = "composite manifest unavailable"
			continue
		}
		if !seen[k] {
			c.ByPlugin[p.plan.PluginID] = append(c.ByPlugin[p.plan.PluginID], k)
			seen[k] = true
		}
		if !p.eligible {
			c.Invalid[k] = "composite plugin unavailable"
			continue
		}
		parent, target := s.Upstreams[k.Parent], s.Upstreams[d.Target]
		meta := s.CompositeTargets[d.Target]
		d.Quota = meta.Quota
		if !current || target.Kind != "rest" || target.REST == nil || target.AuditDomain.OwnerTeamID != meta.OwnerTeam || target.AuditDomain.EpochID != d.Epoch || !d.Quota.Valid() ||
			!composite.InScope(parent.Tenant, parent.AuditDomain.OwnerTeamID, target.Tenant, meta.OwnerTeam) || !slices.Contains(p.tool.Dependencies, name) {
			c.Invalid[k] = "composite dependency requires review"
			continue
		}
		dep, ok := prepared[d.OperationKey]
		if !ok {
			rule, err := s.InvocationPlan(d.Target, d.Name)
			if err == nil && composite.Allowed(target.REST.Operations[d.Name], rule) {
				dep, err = target.REST.PrepareDependency(d.Name)
				if err != nil {
					dep = nil
				}
			}
			prepared[d.OperationKey] = dep
		}
		if dep == nil {
			c.Invalid[k] = "composite operation unavailable"
			continue
		}
		internal := dep.Contract.InternalDigest()
		if !bytes.Equal(public, dep.Contract.Public[:]) || !bytes.Equal(private, internal[:]) {
			c.Invalid[k] = "composite contract requires review"
			continue
		}
		d.Prepared = dep
		p.plan.Dependencies[name] = d
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for k := range seen {
		p := plans[k]
		if c.Invalid[k] != "" {
			continue
		}
		if len(p.plan.Dependencies) != len(p.tool.Dependencies) || p.tool.Validate() != nil {
			c.Invalid[k] = "incomplete composite binding"
			continue
		}
		p.plan.Input = toolschema.Compile(p.tool.InputSchema)
		p.plan.Output = toolschema.Compile(p.tool.OutputSchema)
	}
	return nil
}

// Called only after ordinary virtual-server policy and owner approval checks.
// The manifest supplies both schemas, even if a cached catalog entry is stale.
func (plans candidates) publish(s *config.Snapshot, vs config.VirtualServer, k composite.ToolKey, tool *mcp.Tool, ready func(composite.Ticket) bool) string {
	c := &s.Publications
	if reason := c.Invalid[k]; reason != "" {
		return reason
	}
	p := plans[k]
	if p == nil || p.plan.Input == nil || p.plan.Output == nil {
		return "composite binding unavailable"
	}
	plan := p.plan
	plan.PublicationKey = composite.PublicationKey{Server: vs.AuditDomain.ResourceID, Exposed: tool.Name}
	plan.ServerEpoch = vs.AuditDomain.EpochID
	if ready == nil || !ready(plan.Ticket) {
		c.Pending[plan.PublicationKey] = plan
		return "composite worker not ready"
	}
	c.Active[plan.PublicationKey] = plan
	s.CompositeSources[k.Parent] = composite.Source{OwnerTeam: s.Upstreams[k.Parent].AuditDomain.OwnerTeamID, Digest: plan.Digest, Revision: plan.ParentVersion}
	*tool = mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: p.tool.InputSchema, OutputSchema: p.tool.OutputSchema}
	return ""
}
