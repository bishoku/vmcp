package store

import (
	"context"
	"errors"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/jackc/pgx/v5"
)

type ToolGrant struct {
	ConsumerProject   string `json:"consumerProject,omitempty"`
	ConsumerTeam      string `json:"consumerTeam,omitempty"`
	UpstreamOwnerTeam string `json:"upstreamOwnerTeam,omitempty"`
	CanDecide         bool   `json:"canDecide"`
	VirtualServer     string `json:"virtualServer"`
	Upstream          string `json:"upstream"`
	Tool              string `json:"tool"`
	Status            string `json:"status"`
	Reason            string `json:"reason"`
	Actor             string `json:"actor"`
	Version           int64  `json:"version"`
}

type GrantFilter struct {
	Upstream, Server, Status, Search, Queue string
	Limit, Offset                           int
}

type GrantDecisions struct {
	Approve bool `json:"approved"`
	Reject  bool `json:"rejected"`
	Revoke  bool `json:"revoked"`
}
type GrantPage struct {
	Decisions map[string]GrantDecisions `json:"decisions"`
	Items     []ToolGrant               `json:"items"`
	Counts    map[string]int            `json:"counts,omitempty"`
	Total     int                       `json:"total"`
}

func grantSource(ctx context.Context, args *queryArgs, f GrantFilter) string {
	q := ` FROM tool_grants g JOIN virtual_servers v ON v.id=g.virtual_server_id JOIN upstreams u ON u.id=g.upstream_id JOIN projects p ON p.id=v.project_id LEFT JOIN teams pt ON pt.id=p.owner_team_id LEFT JOIN teams ut ON ut.id=u.owner_team_id WHERE (` + args.vsPredicate(ctx, "v") + " OR " + args.upstreamConfigurationPredicate(ctx) + ")"
	switch f.Queue {
	case "review":
		q += " AND g.status='pending' AND (" + args.configurationGrantDecisionSQL(ctx, "approve") + " OR " + args.configurationGrantDecisionSQL(ctx, "reject") + ")"
	case "outgoing":
		if c, ok := configurationFrom(ctx); ok {
			q += " AND " + args.configurationPermissionSQL(c.Policy, c.Who, "virtual_servers.read", "virtual_server", "v")
		} else {
			q += " AND " + args.vsPredicate(ctx, "v")
		}
	}
	if f.Upstream != "" {
		q += " AND u.slug=" + args.bind(f.Upstream)
	}
	if f.Server != "" {
		q += " AND v.slug=" + args.bind(f.Server)
	}
	if f.Search != "" {
		q += " AND strpos(lower(concat_ws(' ',v.slug,u.slug,g.tool_name,p.slug,pt.slug,ut.slug,g.reason,g.actor)),lower(" + args.bind(f.Search) + "::text))>0"
	}
	return q
}

// Count only requests visible to this caller, in one query for the whole inventory.
func (t *Tx) PendingToolGrants(ctx context.Context, upstream string) (map[string]int, error) {
	var args queryArgs
	q := "SELECT u.slug,count(*)" + grantSource(ctx, &args, GrantFilter{Upstream: upstream}) + " AND g.status='pending' GROUP BY u.slug"
	return t.grantCounts(ctx, q, args)
}
func (t *Tx) grantCounts(ctx context.Context, q string, args queryArgs) (map[string]int, error) {
	rows, err := t.q.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		counts[key] = n
	}
	return counts, rows.Err()
}
func (t *Tx) ListToolGrants(ctx context.Context) ([]ToolGrant, error) {
	page, err := t.SearchToolGrants(ctx, GrantFilter{})
	return page.Items, err
}
func (t *Tx) SearchToolGrants(ctx context.Context, f GrantFilter) (GrantPage, error) {
	var page GrantPage
	var args queryArgs
	from := grantSource(ctx, &args, f)
	if f.Limit > 0 {
		counts, err := t.grantCounts(ctx, "SELECT g.status,count(*)"+from+" GROUP BY g.status", args)
		if err != nil {
			return page, err
		}
		page.Counts = counts
		for status, n := range counts {
			if f.Status == "" || status == f.Status {
				page.Total += n
			}
		}
	}
	if f.Status != "" {
		from += " AND g.status=" + args.bind(f.Status)
	}
	q := `SELECT v.slug,u.slug,g.tool_name,g.status,g.reason,g.actor,g.version,p.slug,COALESCE(pt.slug,''),COALESCE(ut.slug,''),` + args.configurationGrantDecisionSQL(ctx, "approve") + "," + args.configurationGrantDecisionSQL(ctx, "reject") + "," + args.configurationGrantDecisionSQL(ctx, "revoke") + from + " ORDER BY v.slug,u.slug,g.tool_name"
	if f.Limit > 0 {
		q += " LIMIT " + args.bind(f.Limit) + " OFFSET " + args.bind(f.Offset)
	}
	page.Decisions = map[string]GrantDecisions{}
	items, err := t.readGrants(ctx, q, args, page.Decisions)
	page.Items = items
	if f.Limit == 0 {
		page.Total = len(items)
	}
	return page, err
}
func (t *Tx) readGrants(ctx context.Context, q string, args queryArgs, decisions map[string]GrantDecisions) ([]ToolGrant, error) {
	rows, err := t.q.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ToolGrant{}
	for rows.Next() {
		var v ToolGrant
		var d GrantDecisions
		if err := rows.Scan(&v.VirtualServer, &v.Upstream, &v.Tool, &v.Status, &v.Reason, &v.Actor, &v.Version, &v.ConsumerProject, &v.ConsumerTeam, &v.UpstreamOwnerTeam, &d.Approve, &d.Reject, &d.Revoke); err != nil {
			return nil, err
		}
		v.CanDecide = d.Approve || d.Reject || d.Revoke
		decisions[v.Upstream] = d
		out = append(out, v)
	}
	return out, rows.Err()
}
func (t *Tx) PutToolGrant(ctx context.Context, g ToolGrant) error {
	return t.putToolGrant(ctx, g, nil)
}

func (t *Tx) putToolGrant(ctx context.Context, g ToolGrant, changed *bool) error {
	if c, ok := configurationFrom(ctx); ok {
		body := map[string]any{"status": g.Status, "virtualserver": g.VirtualServer, "upstream": g.Upstream}
		if err := t.checkConfigurationGrant(ctx, c, body); err != nil {
			return err
		}
	}

	if (g.Status == "rejected" || g.Status == "revoked") && strings.TrimSpace(g.Reason) == "" {
		return apierror.Validation([]apierror.FieldError{vf("/reason", "a reason is required for rejection or revocation")})
	}
	if len(g.Reason) > 2000 || strings.TrimSpace(g.Tool) == "" {
		return apierror.Validation([]apierror.FieldError{vf("/tool", "tool required and reason limited to 2000 bytes")})
	}
	if g.Status != "pending" && g.Status != "approved" && g.Status != "rejected" && g.Status != "revoked" {
		return apierror.Validation([]apierror.FieldError{vf("/status", "must be pending, approved, rejected or revoked")})
	}
	var vsID, upID, upOwner, vsOwner string
	err := t.q.QueryRow(ctx, `SELECT v.id::text,u.id::text,COALESCE(ut.slug,''),COALESCE(pt.slug,'') FROM virtual_servers v JOIN projects p ON p.id=v.project_id CROSS JOIN upstreams u LEFT JOIN teams ut ON ut.id=u.owner_team_id LEFT JOIN teams pt ON pt.id=p.owner_team_id WHERE v.slug=$1 AND u.slug=$2 AND EXISTS(SELECT 1 FROM upstream_tools WHERE upstream_id=u.id AND name=$3)`, g.VirtualServer, g.Upstream, g.Tool).Scan(&vsID, &upID, &upOwner, &vsOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		return apierror.NotFound("tool or virtual server", g.Tool)
	}
	if err != nil {
		return err
	}
	t.watch(ctx, "tool-grant", vsID+"/"+upID+"/"+g.Tool)
	if g.Status == "pending" {
		if err = t.checkOwner(ctx, vsOwner); err != nil {
			return err
		}
		if upOwner == "" {
			g.Status = "approved"
		}
	} else {
		if err = t.checkOwner(ctx, upOwner); err != nil {
			return err
		}
	}
	var version int64
	var status, reason string
	err = t.q.QueryRow(ctx, `SELECT version,status,reason FROM tool_grants WHERE virtual_server_id=$1::uuid AND upstream_id=$2::uuid AND tool_name=$3`, vsID, upID, g.Tool).Scan(&version, &status, &reason)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if version != g.Version {
			return apierror.PreconditionFailed()
		}
		if g.Status == "pending" && status == "approved" {
			return apierror.Forbidden("approved grants must be revoked by their upstream owner")
		}
		if g.Status == "rejected" && status == "approved" {
			return apierror.Forbidden("revoke an approved grant before rejecting a new request")
		}
	} else if g.Version != 0 {
		return apierror.PreconditionFailed()
	}
	if g.Status == "rejected" && status != "pending" && status != "rejected" {
		return apierror.Forbidden("only pending requests can be rejected")
	}
	if g.Status == "revoked" && status != "approved" && status != "revoked" {
		return apierror.Forbidden("only approved grants can be revoked")
	}
	// Only the first same-team request is automatic. A renewed request
	// must remain pending across retries until the provider approves it.
	if g.Status == "pending" && upOwner == vsOwner && status == "" {
		g.Status = "approved"
	}
	if err == nil && status == g.Status && reason == g.Reason {
		return nil
	}
	a, _ := AccessFrom(ctx)
	g.Actor = a.Actor
	// Composite grant identities are not slugs; auditTarget's slug guard would
	// discard them. These identifiers were resolved against existing DB records.
	if t.targets != nil {
		t.targets["tool-grant:"+g.VirtualServer+"/"+g.Upstream+"/"+g.Tool] = true
	}
	_, err = t.q.Exec(ctx, `INSERT INTO tool_grants(virtual_server_id,upstream_id,tool_name,status,reason,actor) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6) ON CONFLICT(virtual_server_id,upstream_id,tool_name) DO UPDATE SET status=$4,reason=$5,actor=$6,version=tool_grants.version+1,updated_at=now()`, vsID, upID, g.Tool, g.Status, g.Reason, g.Actor)
	if err == nil && changed != nil {
		*changed = true
	}
	return err
}

// ToolCatalog exposes only discoverable metadata, never connection details.
type ToolCatalogEntry struct {
	Upstream    string `json:"upstream"`
	OwnerTeam   string `json:"ownerTeam"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (t *Tx) ToolCatalog(ctx context.Context, after string, limit int) ([]ToolCatalogEntry, bool, error) {
	rows, err := t.q.Query(ctx, `SELECT u.slug,COALESCE(t.slug,''),ut.name,ut.description FROM upstream_tools ut JOIN upstreams u ON u.id=ut.upstream_id LEFT JOIN teams t ON t.id=u.owner_team_id WHERE u.enabled AND (u.slug||'/'||ut.name)>$1 ORDER BY u.slug,ut.name LIMIT $2`, after, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []ToolCatalogEntry{}
	for rows.Next() {
		var v ToolCatalogEntry
		if err := rows.Scan(&v.Upstream, &v.OwnerTeam, &v.Name, &v.Description); err != nil {
			return nil, false, err
		}
		out = append(out, v)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}
