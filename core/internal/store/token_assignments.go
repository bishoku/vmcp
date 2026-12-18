package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/jackc/pgx/v5"
)

// TokenGrant deliberately excludes principal, mapping and raw permissions.
type TokenGrant struct {
	RoleIDs       []string    `json:"roleIds"`
	Scope         authz.Scope `json:"scope"`
	CaptureScopes []string    `json:"captureScopes"`
	Enabled       *bool       `json:"enabled"`
}
type GrantRef struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}
type GrantUpdate struct {
	GrantRef
	TokenGrant
}
type TokenChanges struct {
	Add          []TokenGrant     `json:"add"`
	Update       []GrantUpdate    `json:"update"`
	Remove       []GrantRef       `json:"remove"`
	RoleVersions map[string]int64 `json:"roleVersions"`
}
type TokenAssignments struct {
	Items    []authz.Assignment `json:"items"`
	ETag     string             `json:"etag"`
	tokenID  string
	editable bool
}

// One statement gives a consistent snapshot even outside a write transaction.
// Include role versions so editing a shared role invalidates stale previews.
func (t *Tx) TokenAssignments(ctx context.Context, slug string) (TokenAssignments, error) {
	var out TokenAssignments
	if err := authorizationAdmin(ctx); err != nil {
		return out, err
	}
	var version int64
	var roles map[string]int64
	err := t.q.QueryRow(ctx, `
 SELECT t.id::text,t.version,t.scope='read' AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>now()),
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',a.id,'version',a.version,'roleIds',a.role_ids,
 'principal',jsonb_build_object('kind','control_token','id',t.id),
 'scope',jsonb_strip_nulls(jsonb_build_object('kind',a.scope_kind,'id',a.scope_id,'epoch',a.epoch_id,'ownerTeam',a.owner_team_id)),
 'captureScopes',a.capture_scopes,'enabled',a.enabled) ORDER BY a.id)
 FROM authorization_assignments a WHERE a.principal_kind='control_token' AND a.principal_id=t.id::text),'[]'),
 (SELECT jsonb_object_agg(r.id,r.version) FROM authorization_assignments a JOIN authorization_roles r ON r.id=ANY(a.role_ids)
 WHERE a.principal_kind='control_token' AND a.principal_id=t.id::text)
 FROM admin_tokens t WHERE t.tenant_id=`+tenantSQL+` AND t.slug=$1`, slug).Scan(&out.tokenID, &version, &out.editable, &out.Items, &roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, apierror.NotFound("admin token", slug)
	}
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal([]any{out.tokenID, version, out.Items, roles})
	if err != nil {
		return out, err
	}
	out.ETag = fmt.Sprintf("%x", sha256.Sum256(raw))
	return out, nil
}

func sameGrant(a, b authz.Assignment) bool {
	return a.Scope == b.Scope && a.Enabled == b.Enabled && slices.Equal(a.RoleIDs, b.RoleIDs) && slices.Equal(a.CaptureScopes, b.CaptureScopes)
}

// ChangeTokenAssignments checks the complete snapshot under the existing authorization lock.
func (t *Tx) ChangeTokenAssignments(ctx context.Context, slug, match string, c TokenChanges) (TokenAssignments, error) {
	var empty TokenAssignments
	if err := t.lockAuthorization(ctx); err != nil {
		return empty, err
	}
	current, err := t.TokenAssignments(ctx, slug)
	if err != nil {
		return empty, err
	}
	if match != current.ETag {
		return empty, apierror.PreconditionFailed()
	}
	if !current.editable {
		return empty, apierror.New(409, "token_not_editable", "Token not editable", "Only active restricted tokens can be edited")
	}
	if err := t.applyTokenChanges(ctx, current, c, "/add"); err != nil {
		return empty, err
	}
	return t.TokenAssignments(ctx, slug)
}

func (t *Tx) applyTokenChanges(ctx context.Context, current TokenAssignments, c TokenChanges, addPath string) error {
	if len(c.Add)+len(c.Update)+len(c.Remove) == 0 {
		return roleValidation("/", "no assignment changes")
	}
	existing := map[string]authz.Assignment{}
	for _, a := range current.Items {
		existing[a.ID] = a
	}
	take := func(ref GrantRef) error {
		a, ok := existing[ref.ID]
		if !ok || ref.Version != a.Version {
			return apierror.PreconditionFailed()
		}
		delete(existing, ref.ID)
		return nil
	}
	for _, r := range c.Remove {
		if err := take(r); err != nil {
			return err
		}
	}
	for _, u := range c.Update {
		if err := take(u.GrantRef); err != nil {
			return err
		}
	}
	ids := map[string]bool{}
	for _, g := range c.Add {
		for _, id := range g.RoleIDs {
			ids[id] = true
		}
	}
	for _, g := range c.Update {
		for _, id := range g.RoleIDs {
			ids[id] = true
		}
	}
	if len(ids) != len(c.RoleVersions) {
		return roleValidation("/roleVersions", "supply a version for each selected role")
	}
	var keys []string
	for id := range ids {
		if c.RoleVersions[id] <= 0 {
			return roleValidation("/roleVersions", "missing role version")
		}
		keys = append(keys, id)
	}
	if len(keys) > 0 {
		var versions map[string]int64
		if err := t.q.QueryRow(ctx, `SELECT jsonb_object_agg(id,version) FROM authorization_roles WHERE id::text=ANY($1::text[])`, keys).Scan(&versions); err != nil {
			return err
		}
		for _, id := range keys {
			if versions[id] != c.RoleVersions[id] {
				return apierror.PreconditionFailed()
			}
		}
	}
	for _, r := range c.Remove {
		if err := t.DeleteAuthorizationAssignment(ctx, r.ID, r.Version); err != nil {
			return err
		}
	}
	save := func(path, id string, version *int64, g TokenGrant) error {
		if g.Enabled == nil {
			return roleValidation(path+"/enabled", "choose assignment status")
		}
		if g.Scope.Epoch != "" || g.Scope.OwnerTeam != "" {
			unchangedPin := slices.ContainsFunc(current.Items, func(a authz.Assignment) bool { return id == a.ID && g.Scope == a.Scope })
			if !unchangedPin {
				return roleValidation(path+"/scope", "choose a live resource without historical pins")
			}
		}
		slices.Sort(g.CaptureScopes)
		a, err := t.SaveAuthorizationAssignment(ctx, id, AssignmentInput{Principal: authz.Principal{Kind: "control_token", ID: current.tokenID}, RoleIDs: g.RoleIDs, Scope: g.Scope, CaptureScopes: g.CaptureScopes, Enabled: *g.Enabled}, version, "")
		if err != nil {
			var problem *apierror.Error
			if errors.As(err, &problem) {
				for i := range problem.Errors {
					problem.Errors[i].Field = path + problem.Errors[i].Field
				}
			}
			return err
		}
		for _, other := range existing {
			slices.Sort(other.CaptureScopes)
			if sameGrant(a, other) {
				return roleValidation(path, "duplicate assignment")
			}
		}
		existing[a.ID] = a
		return nil
	}
	for i, u := range c.Update {
		if err := save(fmt.Sprintf("/update/%d", i), u.ID, &u.Version, u.TokenGrant); err != nil {
			return err
		}
	}
	for i, g := range c.Add {
		if err := save(fmt.Sprintf("%s/%d", addPath, i), "", nil, g); err != nil {
			return err
		}
	}
	return nil
}
