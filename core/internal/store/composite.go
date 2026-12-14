package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/jackc/pgx/v5"
)

// The writable definition deliberately contains no caller-supplied hashes,
// grants, activation switch or network settings.
type CompositeDefinition struct {
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	OwnerTeam   string          `json:"ownerTeam,omitempty"`
	PluginID    string          `json:"pluginId"`
	Tools       []CompositeTool `json:"tools"`
}
type CompositeTool struct {
	Name     string             `json:"name"`
	Bindings []CompositeBinding `json:"bindings"`
}
type CompositeBinding struct {
	Dependency string `json:"dependency"`
	Upstream   string `json:"upstream"`
	Operation  string `json:"operation"`
}
type CompositeDraft struct {
	Enabled        bool                 `json:"enabled"`
	PluginEligible bool                 `json:"pluginEligible"`
	PluginName     string               `json:"pluginName"`
	PluginVersion  string               `json:"pluginVersion"`
	Issues         []CompositeIssue     `json:"issues,omitempty"`
	Selections     []CompositeSelection `json:"selections,omitempty"`
	NeedsReview    bool                 `json:"needsReview"`
	Definition     CompositeDefinition  `json:"definition"`
	Version        int64                `json:"version"`
	Digest         string               `json:"sha256"`
}

func (t *Tx) compositeOwner(ctx context.Context, slug string) (string, error) {
	if slug == "" {
		return "", nil
	}
	team, ok, err := t.configurationResource(ctx, "team", slug)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", apierror.NotFound("team", slug)
	}
	return team.ID, nil
}

// Checked at admission and again under the configuration revision lock or
// repeatable-read snapshot. The owner of an existing draft cannot be reassigned.
func (t *Tx) checkComposite(ctx context.Context, c configurationPolicy) error {
	op := c.Operation
	var r authz.Resource
	switch op.Verb {
	case "options", "create":
		owner, _ := configString(op.Body, "ownerteam")
		id, err := t.compositeOwner(ctx, owner)
		if err != nil {
			return err
		}
		r = authz.Resource{Tenant: c.Policy.Tenant, Kind: "upstream", OwnerTeam: id}
		if err := c.require("upstreams.create", r); err != nil {
			return err
		}
	case "read", "update":
		old, ok, err := t.configurationResource(ctx, "upstream", op.Slug)
		if err != nil {
			return err
		}
		if !ok {
			return apierror.NotFound("upstream", op.Slug)
		}
		r = old
		if err := c.require("upstreams.read", r); err != nil {
			return err
		}
		if op.Verb == "update" {
			if err := c.require("upstreams.update", r); err != nil {
				return err
			}
		}
	default:
		return apierror.Forbidden("unknown composite operation")
	}
	return c.require("upstreams.connection.update", r)
}

// Resolve the provider independently of the editing rights on the parent.
// A missing or invisible target yields the same denial.
func (t *Tx) compositeTargets(ctx context.Context, names map[string]map[string]bool) (map[string]authz.Resource, error) {
	targets, err := t.configurationResources(ctx, "upstream", slices.Collect(maps.Keys(names)))
	if err != nil {
		return nil, err
	}
	c, authorized := configurationFrom(ctx)
	for name := range names {
		r, ok := targets[name]
		if !ok || !authorized || c.require("upstreams.read", r) != nil || c.require("upstreams.catalog.read", r) != nil {
			return nil, apierror.Forbidden("REST target unavailable or not readable")
		}
	}
	return targets, nil
}

func (t *Tx) Composite(ctx context.Context, slug string) (CompositeDraft, error) {
	var out CompositeDraft
	d := &out.Definition
	d.Slug = slug
	var id, owner, tenant string
	var eligible bool
	err := t.q.QueryRow(ctx, `SELECT u.enabled,p.name,p.version,coalesce(u.owner_team_id::text,''),vmcp_tenant_id(),coalesce((`+eligiblePlugin+`),false),u.id::text,u.name,u.description,coalesce(tm.slug,''),u.version,b.plugin_id::text,encode(b.digest,'hex')
 FROM upstreams u JOIN composite_bindings b ON b.upstream_id=u.id
 JOIN plugin_versions p ON p.id=b.plugin_id AND p.tenant_id=u.tenant_id
 LEFT JOIN teams tm ON tm.id=u.owner_team_id
 WHERE u.tenant_id=`+tenantSQL+` AND u.slug=$1 AND u.kind='composite_rest'`, slug).Scan(&out.Enabled, &out.PluginName, &out.PluginVersion, &owner, &tenant, &eligible, &id, &d.Name, &d.Description, &d.OwnerTeam, &out.Version, &d.PluginID, &out.Digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, apierror.NotFound("composite upstream", slug)
	}
	if err != nil {
		return out, err
	}
	// Report drift without silently rebinding. Publication must still verify
	// the exact pinned contracts against its own immutable snapshot.
	out.PluginEligible = eligible
	out.NeedsReview = !eligible
	rows, err := t.q.Query(ctx, `SELECT e.tool,e.dependency,u.slug,e.operation,e.target_epoch::text,
 CASE WHEN NOT u.enabled THEN 'REST upstream disabled' WHEN u.version<>e.target_version THEN 'Provider configuration changed' WHEN u.invocation_security_revision<>e.target_security_revision THEN 'Invocation policy changed' ELSE '' END,encode(e.public_digest,'hex'),encode(e.internal_digest,'hex')
 FROM composite_dependencies e
 JOIN upstreams u ON u.id=e.target_id WHERE e.upstream_id=$1 AND u.tenant_id=`+tenantSQL+` ORDER BY e.tool,e.dependency`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var edges []reviewedEdge
	for rows.Next() {
		var tool string
		var b CompositeBinding
		var edge reviewedEdge
		if err := rows.Scan(&tool, &b.Dependency, &b.Upstream, &b.Operation, &edge.epoch, &edge.reason, &edge.public, &edge.private); err != nil {
			return out, err
		}
		if len(d.Tools) == 0 || d.Tools[len(d.Tools)-1].Name != tool {
			d.Tools = append(d.Tools, CompositeTool{Name: tool})
		}
		last := &d.Tools[len(d.Tools)-1]
		last.Bindings = append(last.Bindings, b)

		edge.tool, edge.binding = tool, b
		edges = append(edges, edge)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	targets := d.selection()
	resources, err := t.compositeTargets(ctx, targets)
	if err != nil {
		return CompositeDraft{}, err
	}
	security, err := t.InvocationSecurity(ctx)
	if err != nil {
		return CompositeDraft{}, err
	}
	contracts, err := t.reviewContracts(ctx, owner, targets, security)
	if err != nil {
		return CompositeDraft{}, err
	}
	for _, edge := range edges {
		b := edge.binding
		r := resources[b.Upstream]
		if r.Epoch != edge.epoch || !composite.InScope(tenant, owner, r.Tenant, r.OwnerTeam) {
			edge.reason = "Provider ownership changed"
		}
		contract, ok := contracts[b.Upstream].operations[b.Operation]
		if reason := edge.issue(contract, ok); reason != "" {
			out.NeedsReview = true
			out.Issues = append(out.Issues, CompositeIssue{edge.tool, b.Dependency, reason})
		}
	}
	if err := t.reviewSelections(ctx, id, owner, &out, security); err != nil {
		return CompositeDraft{}, err
	}
	return out, nil
}

// SaveComposite runs inside Store.Do. The upstream write advances the same
// configuration revision as all other sources. A failed pin rolls it back.
func (t *Tx) SaveComposite(ctx context.Context, d CompositeDefinition, match *int64) (CompositeDraft, error) {
	t.watch(ctx, "upstream", d.Slug)
	var zero CompositeDraft
	if !ValidSlug(d.Slug) || strings.TrimSpace(d.Name) == "" || len(d.Name) > 120 || len(d.Description) > 1000 || !audit.ValidID(d.PluginID) || len(d.Tools) == 0 {
		return zero, invalidPlugin("provide a valid slug, name (1-120 characters), description (up to 1000), pluginId and at least one tool")
	}
	owner, err := t.compositeOwner(ctx, d.OwnerTeam)
	if err != nil {
		return zero, err
	}
	var id string
	if match == nil {
		err = t.q.QueryRow(ctx, `INSERT INTO upstreams(tenant_id,slug,name,description,owner_team_id,kind,url,transport,enabled)
 VALUES (`+tenantSQL+`,$1,$2,$3,nullif($4,'')::uuid,'composite_rest','','none',false)
 ON CONFLICT (tenant_id,slug) DO NOTHING RETURNING id::text`, d.Slug, d.Name, d.Description, owner).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, apierror.AlreadyExists("upstream", d.Slug)
		}
	} else {
		err = t.q.QueryRow(ctx, `UPDATE upstreams SET name=$2,description=$3,version=version+1,updated_at=now()
 WHERE tenant_id=`+tenantSQL+` AND slug=$1 AND kind='composite_rest' AND version=$4
 AND owner_team_id IS NOT DISTINCT FROM nullif($5,'')::uuid RETURNING id::text`, d.Slug, d.Name, d.Description, *match, owner).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, apierror.PreconditionFailed()
		}
	}
	if err != nil {
		return zero, err
	}
	v, err := t.ResolvePlugin(ctx, d.PluginID, id)
	if err != nil {
		return zero, err
	}
	if err := d.validateTools(v); err != nil {
		return zero, err
	}
	pins, err := t.pinComposite(ctx, d, owner)
	if err != nil {
		return zero, err
	}
	data, err := json.Marshal(pins)
	if err != nil {
		return zero, err
	}
	if match != nil {
		// Retain grants only for identical implementations, including all conditional edges.
		if _, err = t.q.Exec(ctx, revokeChangedTools, id, data, v.ID); err != nil {
			return zero, err
		}
		if _, err = t.q.Exec(ctx, "DELETE FROM composite_bindings WHERE upstream_id=$1", id); err != nil {
			return zero, err
		}
	}
	if _, err = t.q.Exec(ctx, "INSERT INTO composite_bindings(upstream_id,plugin_id,digest) VALUES($1,$2,decode($3,'hex'))", id, v.ID, v.Digest); err != nil {
		return zero, err
	}
	_, err = t.q.Exec(ctx, `INSERT INTO composite_dependencies(upstream_id,tool,dependency,target_id,operation,target_version,target_security_revision,target_epoch,public_digest,internal_digest) SELECT $1,pins.* FROM (`+incomingPins+`) pins`, id, data)
	if err != nil {
		return zero, err
	}
	if match != nil {
		t.metadataUpstreams = append(t.metadataUpstreams, d.Slug)
		if err := t.pruneMetadata(ctx); err != nil {
			return zero, err
		}
	}
	// Materialize only selected manifest entries for the existing server editor.
	selected := map[string]bool{}
	for _, tool := range d.Tools {
		selected[tool.Name] = true
	}
	var catalog []mcp.Tool
	for _, tool := range v.Tools {
		if selected[tool.Name] {
			catalog = append(catalog, mcp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema, OutputSchema: tool.OutputSchema})
		}
	}
	if _, err = t.ReplaceTools(configurationInternal(ctx), d.Slug, catalog, time.Now()); err != nil {
		return zero, err
	}
	t.auditTarget("upstream", d.Slug)
	return t.Composite(ctx, d.Slug)
}

const incomingPins = `SELECT p.tool,p.dependency,p.target,p.operation,p.version,u.invocation_security_revision,p.epoch,decode(p.public,'hex') AS public_digest,decode(p.internal,'hex') AS internal_digest
 FROM jsonb_to_recordset($2::jsonb) AS p(tool text,dependency text,target uuid,operation text,version bigint,epoch uuid,public text,internal text)
 JOIN upstreams u ON u.id=p.target`

const revokeChangedTools = `WITH incoming AS (` + incomingPins + `),
 previous AS (SELECT tool,dependency,target_id,operation,target_version,target_security_revision,target_epoch,public_digest,internal_digest
 FROM composite_dependencies WHERE upstream_id=$1),
 changed AS ((TABLE previous EXCEPT TABLE incoming) UNION ALL (TABLE incoming EXCEPT TABLE previous))
 UPDATE tool_grants SET status='revoked',version=version+1,updated_at=now()
 WHERE upstream_id=$1 AND status IN ('approved','pending')
 AND (tool_name IN (SELECT tool FROM changed) OR NOT EXISTS
 (SELECT FROM composite_bindings WHERE upstream_id=$1 AND plugin_id=$3))`

type dependencyPin struct {
	Tool       string `json:"tool"`
	Dependency string `json:"dependency"`
	Target     string `json:"target"`
	Operation  string `json:"operation"`
	Version    int64  `json:"version"`
	Epoch      string `json:"epoch"`
	Public     string `json:"public"`
	Internal   string `json:"internal"`
}

func (d CompositeDefinition) selection() map[string]map[string]bool {
	names := map[string]map[string]bool{}
	for _, tool := range d.Tools {
		for _, b := range tool.Bindings {
			if names[b.Upstream] == nil {
				names[b.Upstream] = map[string]bool{}
			}
			names[b.Upstream][b.Operation] = true
		}
	}
	return names
}

// The editor, drift report and save path resolve the same contracts. Recheck
// delegation under the write lock even if the UI previously offered a target.
func (t *Tx) pinComposite(ctx context.Context, d CompositeDefinition, owner string) ([]dependencyPin, error) {
	names := d.selection()
	targets, err := t.compositeTargets(ctx, names)
	if err != nil {
		return nil, err
	}
	c, _ := configurationFrom(ctx)
	for _, r := range targets {
		if !composite.InScope(c.Policy.Tenant, owner, r.Tenant, r.OwnerTeam) || r.Epoch == "" {
			return nil, invalidPlugin("a team composite can only bind REST targets owned by that team")
		}
		if owner == "" && r.OwnerTeam != "" {
			if err := c.require("upstreams.connection.update", authz.Resource{Tenant: c.Policy.Tenant, Kind: "tenant"}); err != nil {
				return nil, err
			}
		}
	}
	security, err := t.InvocationSecurity(ctx)
	if err != nil {
		return nil, err
	}
	providers, err := t.reviewContracts(ctx, owner, names, security)
	if err != nil {
		return nil, err
	}
	var pins []dependencyPin
	for _, tool := range d.Tools {
		for _, b := range tool.Bindings {
			r, p := targets[b.Upstream], providers[b.Upstream]
			contract, ok := p.operations[b.Operation]
			if !ok || p.id != r.ID {
				return nil, invalidPlugin(fmt.Sprintf("%s/%s requires an enabled GET classified read-only by both REST and invocation policy, without identity, step-up or approval requirements", tool.Name, b.Dependency))
			}
			private := contract.InternalDigest()
			pins = append(pins, dependencyPin{tool.Name, b.Dependency, r.ID, b.Operation, p.version, r.Epoch, hex.EncodeToString(contract.Public[:]), hex.EncodeToString(private[:])})
		}
	}
	return pins, nil
}

func (d CompositeDefinition) validateTools(v plugins.Version) error {
	remaining := map[string]map[string]bool{}
	for _, tool := range v.Tools {
		names := map[string]bool{}
		for _, name := range tool.Dependencies {
			names[name] = true
		}
		remaining[tool.Name] = names
	}
	for _, tool := range d.Tools {
		names, ok := remaining[tool.Name]
		if !ok {
			return invalidPlugin("unknown or duplicate tool: " + tool.Name)
		}
		delete(remaining, tool.Name)
		for _, b := range tool.Bindings {
			if !names[b.Dependency] {
				return invalidPlugin("unknown or duplicate dependency for " + tool.Name + ": " + b.Dependency)
			}
			delete(names, b.Dependency)
		}
		if len(names) != 0 {
			return invalidPlugin("every dependency must be bound for " + tool.Name)
		}
	}
	return nil
}
