package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/pii"
	"github.com/bishoku/vmcp/core/internal/policy"
)

// ToolSelection picks one upstream tool for a virtual server.
type ToolSelection struct {
	Upstream string `json:"upstream"`
	Tool     string `json:"tool"`
	Alias    string `json:"alias,omitempty"`
	// Description replaces the upstream description in tools/list; empty uses the upstream text.
	Description string `json:"description,omitempty"`
}

// ResolvedSelection adds the name agents see.
type ResolvedSelection struct {
	ApprovalStatus string `json:"approvalStatus"`
	ToolSelection
	ExposedName string `json:"exposedName"`
	// UpstreamDescription is the current upstream text; DescriptionDrift is true when an override
	// exists and the upstream text changed since the override was written.
	UpstreamDescription string `json:"upstreamDescription"`
	DescriptionDrift    bool   `json:"descriptionDrift"`
	Orphaned            bool   `json:"orphaned"`
}

// VirtualServer is the API read model.
type VirtualServer struct {
	UpstreamMetadata callercontext.Metadata `json:"upstreamMetadata,omitempty"`

	OmniEnabled    bool                       `json:"omniEnabled"`
	Project        string                     `json:"project"`
	OwnerTeam      string                     `json:"ownerTeam"`
	Guidance       *config.Guidance           `json:"guidance,omitempty"`
	HasGuidance    bool                       `json:"hasGuidance"`
	Slug           string                     `json:"slug"`
	Name           string                     `json:"name"`
	Description    string                     `json:"description"`
	Enabled        bool                       `json:"enabled"`
	AuthRequired   bool                       `json:"authRequired"`
	ClientFeatures config.ClientFeatures      `json:"clientFeatures"`
	PII            pii.Config                 `json:"pii"`
	Policy         policy.Config              `json:"policy"`
	RateLimit      *int                       `json:"rateLimitPerMinute"`
	Endpoint       string                     `json:"endpoint"`
	Tools          []ResolvedSelection        `json:"tools"`
	Catalog        []ResolvedCatalogSelection `json:"catalog"`
	Version        int64                      `json:"version"`
	CreatedAt      time.Time                  `json:"createdAt"`
	UpdatedAt      time.Time                  `json:"updatedAt"`
}

// VirtualServerInput is the writable part of a virtual server.
type VirtualServerInput struct {
	UpstreamMetadata callercontext.Metadata
	OmniEnabled      *bool
	Project          *string
	Guidance         *config.Guidance
	Name             string
	Description      string
	Enabled          bool
	AuthRequired     bool
	ClientFeatures   config.ClientFeatures
	PII              pii.Config
	Policy           policy.Config
	RateLimit        *int
	Tools            []ToolSelection
	Catalog          []CatalogSelection
}

// VirtualServerPatch is a JSON merge patch; a non-nil Tools replaces the list.
type VirtualServerPatch struct {
	UpstreamMetadata  callercontext.Metadata
	OmniEnabled       *bool
	Project           *string
	Guidance          *config.GuidancePatch
	Name, Description *string
	Enabled           *bool
	AuthRequired      *bool
	PII               *pii.Config
	Policy            *policy.Config
	RateLimitSet      bool
	RateLimit         *int
	ClientFeatures    *config.ClientFeatures
	Catalog           *[]CatalogSelection
	Tools             *[]ToolSelection
}

type vsRow struct {
	VirtualServer
	id string
}

const vsSelect = `
	SELECT v.omni_enabled, v.id::text, v.slug, v.name, v.description, v.enabled, v.auth_required, v.pii_config, v.tool_policy,v.client_features, v.rate_limit_per_minute, v.version, v.created_at, v.updated_at, v.guidance, COALESCE((SELECT jsonb_object_agg(u.slug,m.value) FROM jsonb_each(v.upstream_metadata) m JOIN upstreams u ON u.id=m.key::uuid AND u.tenant_id=v.tenant_id),'{}'), (SELECT slug FROM projects WHERE id=v.project_id), COALESCE((SELECT t.slug FROM projects p JOIN teams t ON t.id=p.owner_team_id WHERE p.id=v.project_id),'')
	FROM virtual_servers v WHERE v.tenant_id = ` + tenantSQL

func scanVS(row scanner) (*vsRow, error) {
	var r vsRow
	var piiRaw, polRaw, features, guidance []byte
	if err := row.Scan(&r.OmniEnabled, &r.id, &r.Slug, &r.Name, &r.Description, &r.Enabled, &r.AuthRequired, &piiRaw, &polRaw, &features, &r.RateLimit, &r.Version, &r.CreatedAt, &r.UpdatedAt, &guidance, &r.UpstreamMetadata, &r.Project, &r.OwnerTeam); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(piiRaw, &r.PII); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(polRaw, &r.Policy); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(features, &r.ClientFeatures); err != nil {
		return nil, err
	}
	r.Guidance = &config.Guidance{}
	if err := json.Unmarshal(guidance, r.Guidance); err != nil {
		return nil, err
	}
	normalized := r.Guidance.Normalized()
	r.Guidance = &normalized
	r.HasGuidance = !r.Guidance.Empty()
	r.Policy = policy.Normalize(r.Policy)
	r.Endpoint = "/mcp/v1/virtual/" + r.Slug
	r.Tools = []ResolvedSelection{}
	r.Catalog = []ResolvedCatalogSelection{}
	return &r, nil
}

// loadSelections fills Tools of the given rows in operator-chosen order.
func (t *Tx) loadSelections(ctx context.Context, vs []*vsRow) error {
	if len(vs) == 0 {
		return nil
	}
	byID := map[string]*vsRow{}
	ids := make([]string, 0, len(vs))
	for _, v := range vs {
		byID[v.id] = v
		ids = append(ids, v.id)
	}
	rows, err := t.q.Query(ctx, `
		SELECT vt.virtual_server_id::text, u.slug, vt.tool_name, COALESCE(vt.alias, ''), COALESCE(vt.description, ''), COALESCE(ut.description,''),
		       vt.description IS NOT NULL AND vt.description_basis IS DISTINCT FROM ut.description, ut.name IS NULL,
 CASE WHEN u.owner_team_id IS NULL THEN 'not_required'
 WHEN COALESCE(g.status,'') IN ('revoked','rejected','pending') THEN g.status
 WHEN g.status='approved' THEN 'approved'
 WHEN u.owner_team_id=(SELECT owner_team_id FROM projects WHERE id=(SELECT project_id FROM virtual_servers WHERE id=vt.virtual_server_id)) THEN 'same_team'
 ELSE COALESCE(g.status,'required') END
		FROM virtual_server_tools vt JOIN upstreams u ON u.id = vt.upstream_id
		LEFT JOIN upstream_tools ut ON ut.upstream_id = vt.upstream_id AND ut.name = vt.tool_name
 LEFT JOIN tool_grants g ON g.virtual_server_id=vt.virtual_server_id AND g.upstream_id=vt.upstream_id AND g.tool_name=vt.tool_name
		WHERE vt.virtual_server_id = ANY($1::uuid[])
		ORDER BY vt.virtual_server_id, vt.position`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var s ToolSelection
		var upDesc, approval string
		var drift, orphan bool
		if err := rows.Scan(&id, &s.Upstream, &s.Tool, &s.Alias, &s.Description, &upDesc, &drift, &orphan, &approval); err != nil {
			return err
		}
		v := byID[id]
		v.Tools = append(v.Tools, ResolvedSelection{ApprovalStatus: approval, ToolSelection: s, ExposedName: config.ExposedName(s.Upstream, s.Tool, s.Alias),
			UpstreamDescription: upDesc, DescriptionDrift: drift, Orphaned: orphan})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return t.loadCatalogSelections(ctx, byID, ids)
}

func (t *Tx) getVS(ctx context.Context, slug string, lock bool) (*vsRow, error) {
	if err := t.checkVSAccess(ctx, slug); err != nil {
		return nil, err
	}
	args := queryArgs{slug}
	q := vsSelect + ` AND v.slug = $1 AND ` + args.vsPredicate(ctx, "v")
	if lock {
		q += ` FOR UPDATE OF v`
	}
	r, err := scanVS(t.q.QueryRow(ctx, q, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierror.NotFound("virtual server", slug)
	}
	if err != nil {
		return nil, err
	}
	if err := t.loadSelections(ctx, []*vsRow{r}); err != nil {
		return nil, err
	}
	return r, nil
}

// GetVirtualServer returns the resource and its version from the same read.
func (t *Tx) GetVirtualServer(ctx context.Context, slug string) (*VirtualServer, error) {
	r, err := t.getVS(ctx, slug, false)
	if err != nil {
		return nil, err
	}
	return &r.VirtualServer, nil
}

// ListVirtualServers pages through virtual servers ordered by slug.
func (t *Tx) ListVirtualServers(ctx context.Context, after string, limit int, enabled *bool) ([]VirtualServer, bool, error) {
	args := queryArgs{after, enabled, limit + 1}
	q := vsSelect + ` AND ` + args.vsPredicate(ctx, "v") + `
		AND v.slug > $1 AND ($2::boolean IS NULL OR v.enabled = $2)
		ORDER BY v.slug LIMIT $3`
	rows, err := t.q.Query(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	var list []*vsRow
	for rows.Next() {
		r, err := scanVS(rows)
		if err != nil {
			rows.Close()
			return nil, false, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(list) > limit
	if more {
		list = list[:limit]
	}
	if err := t.loadSelections(ctx, list); err != nil {
		return nil, false, err
	}
	out := make([]VirtualServer, len(list))
	for i, r := range list {
		out[i] = r.VirtualServer
	}
	return out, more, nil
}

// validateSelections checks every selection against the database and reports all problems.
func (t *Tx) validateSelections(ctx context.Context, sels []ToolSelection, targets map[string]string) ([]apierror.FieldError, error) {
	var errs []apierror.FieldError
	if len(sels) == 0 {
		return nil, nil
	}
	slugs, names := make([]string, len(sels)), make([]string, len(sels))
	for i, s := range sels {
		slugs[i], names[i] = s.Upstream, s.Tool
	}
	// Resolve only requested pairs. A missing upstream and a missing tool
	// produce different field errors, so preserve both with left joins.
	rows, err := t.q.Query(ctx, `
 SELECT u.id IS NOT NULL,ut.name IS NOT NULL,
 (SELECT jsonb_object_agg(edge.slug,edge.id) FROM (`+restTargets+`) edge)
 FROM unnest($1::text[],$2::text[]) WITH ORDINALITY AS s(slug,name,pos)
 LEFT JOIN upstreams u ON u.slug=s.slug AND u.tenant_id=`+tenantSQL+`
 LEFT JOIN upstream_tools ut ON ut.upstream_id=u.id AND ut.name=s.name
 ORDER BY s.pos`, slugs, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	exposed := map[string]int{}
	selected := map[[2]string]int{}
	for i, s := range sels {
		var known, hasTool bool
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return nil, err
			}
			return nil, errors.New("missing tool selection result")
		}
		var rest map[string]string
		if err := rows.Scan(&known, &hasTool, &rest); err != nil {
			return nil, err
		}
		p := fmt.Sprintf("/tools/%d", i)
		switch {
		case !ValidSlug(s.Upstream):
			continue // already reported by input validation
		case !known:
			errs = append(errs, fe(p+"/upstream", apierror.CodeUnknownUpstream, fmt.Sprintf("upstream %q does not exist", s.Upstream)))
			continue
		case !hasTool:
			errs = append(errs, fe(p+"/tool", apierror.CodeUnknownTool,
				fmt.Sprintf("upstream %q has no cached tool %q; call refresh-tools if it was added recently", s.Upstream, s.Tool)))
			continue
		}
		name := config.ExposedName(s.Upstream, s.Tool, s.Alias)
		if first, dup := exposed[name]; dup {
			errs = append(errs, fe(p, apierror.CodeDuplicateExposed,
				fmt.Sprintf("exposed name %q is already used by /tools/%d; select each tool once and give distinct tools unique names", name, first)))
			continue
		}
		// Storage identifies a selection by upstream and tool even when
		// two aliases would expose different names.
		key := [2]string{s.Upstream, s.Tool}
		if first, dup := selected[key]; dup {
			errs = append(errs, vf(p+"/tool", fmt.Sprintf("already selected at /tools/%d", first)))
			continue
		}
		for slug, id := range rest {
			targets[slug] = id
		}
		selected[key] = i
		exposed[name] = i
	}
	rows.Close()
	return errs, rows.Err()
}

func sameSelections(cur []ResolvedSelection, want []ToolSelection) bool {
	if len(cur) != len(want) {
		return false
	}
	for i := range cur {
		// A drifted override is rewritten so that re-saving acknowledges the upstream change.
		if cur[i].ToolSelection != want[i] || cur[i].DescriptionDrift {
			return false
		}
	}
	return true
}

// Removed and upserted keys are disjoint. Compare description_basis too so
// saving a drifted override acknowledges the latest upstream description.
func (t *Tx) writeSelections(ctx context.Context, vsID string, sels []ToolSelection) error {
	if len(sels) == 0 {
		_, err := t.q.Exec(ctx, `DELETE FROM virtual_server_tools WHERE virtual_server_id=$1::uuid`, vsID)
		return err
	}
	var upstreams, tools, aliases, descriptions []string
	for _, s := range sels {
		upstreams = append(upstreams, s.Upstream)
		tools = append(tools, s.Tool)
		aliases = append(aliases, s.Alias)
		descriptions = append(descriptions, s.Description)
	}
	_, err := t.q.Exec(ctx, `
WITH wanted AS (
 SELECT u.id AS upstream_id,s.tool,NULLIF(s.alias,'') AS alias,(s.pos-1)::integer AS position,
        NULLIF(s.description,'') AS description,
        CASE WHEN s.description<>'' THEN ut.description END AS basis
 FROM unnest($2::text[],$3::text[],$4::text[],$5::text[]) WITH ORDINALITY AS s(slug,tool,alias,description,pos)
 JOIN upstreams u ON u.slug=s.slug AND u.tenant_id=`+tenantSQL+`
 LEFT JOIN upstream_tools ut ON ut.upstream_id=u.id AND ut.name=s.tool
), removed AS (
 DELETE FROM virtual_server_tools old
 WHERE old.virtual_server_id=$1::uuid AND NOT EXISTS (
   SELECT 1 FROM wanted w WHERE w.upstream_id=old.upstream_id AND w.tool=old.tool_name
 )
)
INSERT INTO virtual_server_tools AS current_tools
 (virtual_server_id,upstream_id,tool_name,alias,position,description,description_basis)
SELECT $1::uuid,upstream_id,tool,alias,position,description,basis FROM wanted
ON CONFLICT (virtual_server_id,upstream_id,tool_name) DO UPDATE
 SET alias=excluded.alias,position=excluded.position,description=excluded.description,description_basis=excluded.description_basis
 WHERE (current_tools.alias,current_tools.position,current_tools.description,current_tools.description_basis)
 IS DISTINCT FROM (excluded.alias,excluded.position,excluded.description,excluded.description_basis)`, vsID, upstreams, tools, aliases, descriptions)
	return err
}

// putVirtualServer applies the validated change before ownership is finalized.
func (t *Tx) putVirtualServer(ctx context.Context, slug string, in VirtualServerInput, ifMatch *int64, createOnly bool, cur *vsRow) (Outcome, error) {
	t.watch(ctx, "virtual-server", slug)
	t.auditTarget("virtual-server", slug)
	if in.Tools == nil {
		in.Tools = []ToolSelection{}
	}
	in.PII = normalizePII(in.PII)
	in.Policy = policy.Normalize(in.Policy)
	errs := append(SlugErrors("/slug", slug), ValidateVirtualServerInput(in)...)
	targets := map[string]string{}
	selErrs, err := t.validateSelections(ctx, in.Tools, targets)
	if err != nil {
		return "", err
	}
	if errs = append(errs, selErrs...); len(errs) > 0 {
		return "", apierror.Validation(errs)
	}

	featuresJSON, _ := json.Marshal(in.ClientFeatures)
	piiJSON, err := json.Marshal(in.PII)
	if err != nil {
		return "", err
	}
	polJSON, err := json.Marshal(in.Policy)
	if err != nil {
		return "", err
	}
	if cur == nil {
		cur, err = t.getVS(ctx, slug, true)
	}
	metadata, bindErr := bindMetadata(in.UpstreamMetadata, cur, targets)
	if bindErr != nil {
		return "", bindErr
	}
	if in.Enabled && len(targets) > 0 {
		t.metadataServers = append(t.metadataServers, slug)
	}
	var nf *apierror.Error
	if errors.As(err, &nf) && nf.Code == apierror.CodeNotFound {
		if ifMatch != nil {
			return "", apierror.PreconditionFailed()
		}
		if err := t.validateGuidanceSources(ctx, in.Guidance, nil); err != nil {
			return "", err
		}
		guidance := in.Guidance
		if guidance == nil {
			guidance = &config.Guidance{}
		}
		normalized := guidance.Normalized()
		guidanceJSON, _ := json.Marshal(normalized)
		var id string
		if err := t.q.QueryRow(ctx, `
			INSERT INTO virtual_servers (tenant_id, slug, name, description, enabled, auth_required, pii_config, tool_policy, rate_limit_per_minute,client_features,guidance,omni_enabled,upstream_metadata)
			VALUES (`+tenantSQL+`, $1, $2, $3, $4, $5, $6, $7, $8,$9,$10,$11,$12) RETURNING id::text`,
			slug, in.Name, in.Description, in.Enabled, in.AuthRequired, piiJSON, polJSON, in.RateLimit, featuresJSON, guidanceJSON, in.OmniEnabled != nil && *in.OmniEnabled, metadata).Scan(&id); err != nil {
			return "", mapWriteErr(err, "virtual server", slug)
		}
		if err := t.writeSelections(ctx, id, in.Tools); err != nil {
			return "", err
		}
		if err := t.writeCatalogSelections(ctx, id, in.Catalog); err != nil {
			return "", err
		}
		return Created, nil
	}
	if err != nil {
		return "", err
	}
	if createOnly {
		return "", apierror.AlreadyExists("virtual server", slug)
	}
	if ifMatch != nil && *ifMatch != cur.Version {
		return "", apierror.PreconditionFailed()
	}
	if in.OmniEnabled == nil {
		in.OmniEnabled = &cur.OmniEnabled
	}
	if in.Guidance == nil {
		in.Guidance = cur.Guidance
	}
	if errs := validateGuidance(in); len(errs) > 0 {
		return "", apierror.Validation(errs)
	}
	if err := t.validateGuidanceSources(ctx, in.Guidance, cur.Guidance); err != nil {
		return "", err
	}
	normalized := in.Guidance.Normalized()
	guidanceJSON, _ := json.Marshal(normalized)
	if (in.UpstreamMetadata == nil || reflect.DeepEqual(in.UpstreamMetadata, cur.UpstreamMetadata)) && *in.OmniEnabled == cur.OmniEnabled && jsonEqual(guidanceJSON, mustJSON(cur.Guidance)) && in.ClientFeatures == cur.ClientFeatures && in.Name == cur.Name && in.Description == cur.Description && in.Enabled == cur.Enabled && in.AuthRequired == cur.AuthRequired && reflect.DeepEqual(in.PII, cur.PII) && reflect.DeepEqual(in.Policy, cur.Policy) && equalInt(in.RateLimit, cur.RateLimit) && sameSelections(cur.Tools, in.Tools) && sameCatalogSelections(cur.Catalog, in.Catalog) {
		return Unchanged, nil
	}
	if _, err := t.q.Exec(ctx, `
		UPDATE virtual_servers SET name=$2, description=$3, enabled=$4, auth_required=$5, pii_config=$6, tool_policy=$7, rate_limit_per_minute=$8,client_features=$9, guidance=$10, omni_enabled=$11,upstream_metadata=$12, version = version + 1, updated_at = now()
		WHERE id = $1::uuid`, cur.id, in.Name, in.Description, in.Enabled, in.AuthRequired, piiJSON, polJSON, in.RateLimit, featuresJSON, guidanceJSON, *in.OmniEnabled, metadata); err != nil {
		return "", err
	}
	if !sameSelections(cur.Tools, in.Tools) {
		if err := t.writeSelections(ctx, cur.id, in.Tools); err != nil {
			return "", err
		}
	}
	if !sameCatalogSelections(cur.Catalog, in.Catalog) {
		if err := t.writeCatalogSelections(ctx, cur.id, in.Catalog); err != nil {
			return "", err
		}
	}
	return Updated, nil
}

// PatchVirtualServer applies a JSON merge patch.
func (t *Tx) PatchVirtualServer(ctx context.Context, slug string, p VirtualServerPatch, ifMatch *int64) (*VirtualServer, error) {
	t.watch(ctx, "virtual-server", slug)
	t.auditTarget("virtual-server", slug)
	cur, err := t.getVS(ctx, slug, true)
	if err != nil {
		return nil, err
	}
	in := VirtualServerInput{UpstreamMetadata: p.UpstreamMetadata, OmniEnabled: p.OmniEnabled, Project: p.Project, Guidance: cur.Guidance, ClientFeatures: cur.ClientFeatures, Name: cur.Name, Description: cur.Description, Enabled: cur.Enabled, AuthRequired: cur.AuthRequired, PII: cur.PII, Policy: cur.Policy, RateLimit: cur.RateLimit}
	if p.RateLimitSet {
		in.RateLimit = p.RateLimit
	}
	for _, c := range cur.Catalog {
		in.Catalog = append(in.Catalog, c.CatalogSelection)
	}
	for _, r := range cur.Tools {
		in.Tools = append(in.Tools, r.ToolSelection)
	}
	if p.Guidance != nil {
		merged := p.Guidance.Apply(*cur.Guidance)
		in.Guidance = &merged
	}
	if p.Name != nil {
		in.Name = *p.Name
	}
	if p.Description != nil {
		in.Description = *p.Description
	}
	if p.Enabled != nil {
		in.Enabled = *p.Enabled
	}
	if p.AuthRequired != nil {
		in.AuthRequired = *p.AuthRequired
	}
	if p.PII != nil {
		in.PII = *p.PII
	}
	if p.Policy != nil {
		in.Policy = *p.Policy
	}
	if p.ClientFeatures != nil {
		in.ClientFeatures = *p.ClientFeatures
	}
	if p.Catalog != nil {
		in.Catalog = slices.Clone(*p.Catalog)
	}
	if p.Tools != nil {
		in.Tools = slices.Clone(*p.Tools)
	}
	v, _, err := t.saveVirtualServer(ctx, slug, in, ifMatch, false, cur)
	return v, err
}

// DeleteVirtualServer removes a virtual server and its selections.
func (t *Tx) DeleteVirtualServer(ctx context.Context, slug string, ifMatch *int64) error {
	t.watch(ctx, "virtual-server", slug)
	t.auditTarget("virtual-server", slug)
	cur, err := t.getVS(ctx, slug, true)
	if err != nil {
		return err
	}
	if ifMatch != nil && *ifMatch != cur.Version {
		return apierror.PreconditionFailed()
	}
	_, err = t.q.Exec(ctx, `DELETE FROM virtual_servers WHERE id = $1::uuid`, cur.id)
	return err
}

// normalizePII makes equivalent configs compare equal (nil vs empty slices).
func normalizePII(c pii.Config) pii.Config {
	if len(c.Detectors) == 0 {
		c.Detectors = nil
	}
	if len(c.CustomRules) == 0 {
		c.CustomRules = nil
	}
	return c
}

func mustJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }

// SelectedToolSchemas intentionally excludes other catalog entries and upstream configuration.
type SelectedToolSchemas struct {
	Upstream string          `json:"upstream"`
	Original string          `json:"original"`
	Version  int64           `json:"version"`
	Missing  bool            `json:"missing"`
	Input    json.RawMessage `json:"inputSchema,omitempty"`
	Output   json.RawMessage `json:"outputSchema,omitempty"`
}

// SelectedTool resolves the exposed name and reads only its schemas in one snapshot.
func (t *Tx) SelectedTool(ctx context.Context, slug, exposed string) (SelectedToolSchemas, error) {
	var result SelectedToolSchemas
	err := t.q.QueryRow(ctx, `SELECT u.slug, vt.tool_name, v.version, ut.name IS NULL,
 ut.input_schema, ut.definition->'outputSchema'
 FROM virtual_servers v
 JOIN virtual_server_tools vt ON vt.virtual_server_id=v.id
 JOIN upstreams u ON u.id=vt.upstream_id AND u.tenant_id=v.tenant_id
 LEFT JOIN upstream_tools ut ON ut.upstream_id=u.id AND ut.name=vt.tool_name
 WHERE v.tenant_id=`+tenantSQL+` AND v.slug=$1
 AND COALESCE(NULLIF(vt.alias,''),u.slug || '__' || vt.tool_name)=$2`, slug, exposed).Scan(&result.Upstream, &result.Original, &result.Version, &result.Missing, &result.Input, &result.Output)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, apierror.NotFound("selected tool", exposed)
	}
	return result, err
}
