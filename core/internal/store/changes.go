package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/jackc/pgx/v5"
)

const changePermission = "change_requests.manage"

type Change struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Slug      string         `json:"slug"`
	Operation string         `json:"operation"`
	Reason    string         `json:"reason"`
	Actor     string         `json:"requestedBy"`
	Status    string         `json:"status"`
	ApplyAt   time.Time      `json:"applyAt"`
	Created   time.Time      `json:"createdAt"`
	Applied   *time.Time     `json:"appliedAt,omitempty"`
	Changes   map[string]any `json:"changes,omitempty"`
	Events    []ChangeEvent  `json:"events,omitempty"`
	Manage    bool           `json:"canManage"`
	Approve   bool           `json:"canApprove"`
	Cancel    bool           `json:"canCancel"`
	requester authz.Principal
	scopes    []authz.Resource
}
type ChangeEvent struct {
	Action    string    `json:"action"`
	Actor     string    `json:"actor"`
	At        time.Time `json:"at"`
	Comment   string    `json:"comment,omitempty"`
	Reference string    `json:"externalReference,omitempty"`
}
type ChangeWrite struct {
	Change
	Payload []byte
	Execute string
	Preview bool
}
type changeKey struct{}

func WithChange(ctx context.Context, w *ChangeWrite) context.Context {
	return context.WithValue(ctx, changeKey{}, w)
}
func (c configurationPolicy) canSelfApproveChange() bool {
	return c.Operation.GlobalAdmin && (c.Who.Kind == "oidc" ||
		c.Who == (authz.Principal{Kind: "control_token", ID: "bootstrap"}))
}

func CanManageChanges(ctx context.Context) bool {
	c, ok := configurationFrom(ctx)
	return ok && c.any(changePermission)
}
func conflict() error {
	return apierror.New(409, "change_conflict", "Change conflict", "Resolve the existing change request before editing this resource.")
}
func (t *Tx) changeVersion(ctx context.Context, w *ChangeWrite) (int64, error) {
	table := "upstreams"
	if w.Kind == "virtual_server" {
		table = "virtual_servers"
	}
	var version int64
	err := t.q.QueryRow(ctx, "SELECT COALESCE((SELECT version FROM "+table+" WHERE slug=$1),0)", w.Slug).Scan(&version)
	return version, err
}
func (t *Tx) ensureFree(ctx context.Context, kind, slug string) error {
	var open bool
	err := t.q.QueryRow(ctx, "SELECT EXISTS(SELECT FROM change_requests WHERE kind=$1 AND slug=$2 AND status IN ('pending_approval','scheduled'))", kind, slug).Scan(&open)
	if open {
		return conflict()
	}
	return err
}

// The existing write path owns field validation, defaults and dependency checks.
// A savepoint discards the candidate and all its revision/history side effects.
func (t *Tx) runChange(ctx context.Context, w *ChangeWrite, fn func(*Tx) error) error {
	old, exists, err := t.configurationResource(ctx, w.Kind, w.Slug)
	if err != nil {
		return err
	}
	version, err := t.changeVersion(ctx, w)
	if err != nil {
		return err
	}
	if w.Execute != "" {
		// Configuration changes and token revocation take the same revision lock.
		// Recheck token validity here to close the gap after loading the command.
		if a := t.history.request.Actor; a.Type == "admin-token" {
			var valid bool
			if err := t.q.QueryRow(ctx, "SELECT EXISTS(SELECT FROM admin_tokens WHERE id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp()))", a.ID).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				return apierror.Forbidden("inactive requester")
			}
		}
		var base int64
		var scopes []authz.Resource
		err = t.q.QueryRow(ctx, "SELECT base_version,scopes FROM change_requests WHERE id=$1 AND kind=$2 AND slug=$3 AND status='scheduled' AND apply_at<=now() FOR UPDATE", w.Execute, w.Kind, w.Slug).Scan(&base, &scopes)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrChangeSkipped
		}
		if err != nil {
			return err
		}
		if base != version || len(scopes) == 0 || exists && old != scopes[0] {
			return apierror.PreconditionFailed()
		}
		if err = fn(t); err != nil {
			return err
		}
		next, found, err := t.configurationResource(ctx, w.Kind, w.Slug)
		if err != nil {
			return err
		}
		expected := scopes[len(scopes)-1]
		if found && (next.Project != expected.Project || next.OwnerTeam != expected.OwnerTeam) {
			return apierror.PreconditionFailed()
		}
		if !exists && found {
			scopes[0] = next
		}
		_, err = t.q.Exec(ctx, "UPDATE change_requests SET status='applied',applied_at=clock_timestamp(),payload=NULL,resource_id=COALESCE(resource_id,NULLIF($2,'')::uuid),scopes=$3 WHERE id=$1", w.Execute, next.ID, scopes)
		if err != nil {
			return err
		}
		return t.changeEvent(ctx, w.Execute, "applied", "scheduler", authz.Principal{}, "", "")
	}
	if err = t.ensureFree(ctx, w.Kind, w.Slug); err != nil {
		return err
	}
	if _, err = t.q.Exec(ctx, "SAVEPOINT candidate"); err != nil {
		return err
	}
	k := historyTarget{strings.ReplaceAll(w.Kind, "_", "-"), w.Slug}
	before, err := t.historyState(ctx, k)
	if err != nil {
		return err
	}
	if err = fn(t); err != nil {
		return err
	}
	if err = t.CheckVirtualMetadata(ctx); err != nil {
		return err
	}
	after, err := t.historyState(ctx, k)
	if err != nil {
		return err
	}
	next, found, err := t.configurationResource(ctx, w.Kind, w.Slug)
	if err != nil {
		return err
	}
	if !exists && !found {
		return apierror.PreconditionFailed()
	}
	w.Operation = "update"
	if exists {
		w.scopes = append(w.scopes, old)
	} else {
		w.Operation = "create"
		next.ID = ""
		next.Epoch = ""
	}
	if !found {
		w.Operation = "delete"
	} else if !exists || old.Project != next.Project || old.OwnerTeam != next.OwnerTeam {
		w.scopes = append(w.scopes, next)
	}
	// Omit absent optional fields on create/delete. They carry no change.
	for _, state := range []historyState{before, after} {
		for field, value := range state.values {
			if value == nil || value == "" {
				delete(state.values, field)
			}
		}
	}
	w.Changes = historyDiff(before.values, after.values)
	if strings.HasSuffix(t.history.request.Route, "/invocation-security") {
		w.Changes["invocationSecurity"] = map[string]bool{"redacted": true}
	}
	if _, err = t.q.Exec(ctx, "ROLLBACK TO SAVEPOINT candidate"); err != nil {
		return err
	}
	t.metadataServers = nil
	t.metadataUpstreams = nil
	w.Actor = t.history.request.Actor.Name
	t.history = nil
	if w.Preview {
		return nil
	}
	w.ID, err = audit.NewID()
	if err != nil {
		return err
	}
	encrypted, err := t.box.SealBound(w.Payload, w.ID, "change-request")
	if err != nil {
		return err
	}
	c, _ := configurationFrom(ctx)
	w.Status = "pending_approval"
	err = t.q.QueryRow(ctx, `INSERT INTO change_requests(id,kind,slug,resource_id,base_version,scopes,requester,actor,operation,reason,apply_at,status,changes,payload)
 VALUES($1,$2,$3,NULLIF($4,'')::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING created_at`, w.ID, w.Kind, w.Slug, old.ID, version, w.scopes, c.Who, w.Actor, w.Operation, w.Reason, w.ApplyAt, w.Status, w.Changes, encrypted).Scan(&w.Created)
	if err != nil {
		return err
	}
	return t.changeEvent(ctx, w.ID, "submitted", w.Actor, c.Who, "", "")
}

var ErrChangeSkipped = errors.New("change is no longer due")

func (t *Tx) changeEvent(ctx context.Context, id, action, actor string, who authz.Principal, comment, ref string) error {
	_, err := t.q.Exec(ctx, `INSERT INTO change_request_events(request_id,action,actor,identity_key,comment,external_reference) VALUES($1,$2,$3,$4,$5,$6)`, id, action, actor, who, comment, ref)
	return err
}
func (t *Tx) guardWrites(ctx context.Context, enabled bool) error {
	if t.history == nil {
		return nil
	}
	for k := range t.history.before {
		if k.kind != "upstream" && k.kind != "virtual-server" {
			continue
		}
		if enabled && t.history.request.Route == "POST /api/v1/apply" {
			return apierror.New(409, "change_required", "Approval required", "Submit protected resources individually.")
		}
		if err := t.ensureFree(ctx, strings.ReplaceAll(k.kind, "-", "_"), k.key); err != nil {
			return err
		}
	}
	return nil
}

type ChangeFilter struct {
	Query                  string
	ID, Kind, Slug, Status string
	Offset                 int
}

func (t *Tx) Changes(ctx context.Context, f ChangeFilter, decision bool) ([]Change, error) {
	c, ok := configurationFrom(ctx)
	if !ok {
		return nil, apierror.Forbidden("missing identity")
	}
	var target authz.Resource
	if decision && f.ID == "" {
		return nil, apierror.Forbidden("request ID required")
	}
	if f.Kind != "" {
		if f.Kind != "upstream" && f.Kind != "virtual_server" {
			return nil, apierror.Forbidden("invalid resource")
		}
		r, found, err := t.configurationResource(ctx, f.Kind, f.Slug)
		if err != nil {
			return nil, err
		}
		if !found || c.require(f.Kind+"s.read", r) != nil {
			return nil, apierror.Forbidden("resource read required")
		}
		target = r
	} else if f.ID == "" && !c.any(changePermission) {
		return nil, apierror.Forbidden("change manager required")
	}
	query := `SELECT id::text,kind,slug,operation,reason,actor,status,apply_at,created_at,applied_at,requester,scopes,CASE WHEN $1<>'' THEN changes END
 FROM change_requests WHERE ($1='' OR id=NULLIF($1,'')::uuid) AND ($2='' OR (kind=$2 AND slug=$3 AND resource_id=NULLIF($4,'')::uuid)) AND ($5='' OR status=$5 OR ($5='open' AND status IN ('scheduled','pending_approval')) OR ($5='history' AND status NOT IN ('scheduled','pending_approval')))
 AND ($6='' OR strpos(lower(slug),lower($6))>0) ORDER BY created_at DESC,id`
	if decision {
		query += " FOR UPDATE"
	}
	rows, err := t.q.Query(ctx, query, f.ID, f.Kind, f.Slug, target.ID, f.Status, f.Query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var v Change
		if err = rows.Scan(&v.ID, &v.Kind, &v.Slug, &v.Operation, &v.Reason, &v.Actor, &v.Status, &v.ApplyAt, &v.Created, &v.Applied, &v.requester, &v.scopes, &v.Changes); err != nil {
			return nil, err
		}
		if len(v.scopes) == 0 {
			continue
		}
		own := v.requester == c.Who
		v.Manage = c.require(changePermission, v.scopes...) == nil
		read := c.require(v.Kind+"s.read", v.scopes...) == nil
		// A project assignment follows live ownership. Never expose a former team's
		// request through a project that has since been transferred.
		if v.Kind == "virtual_server" {
			for _, scope := range v.scopes {
				if scope.Project == "" {
					continue
				}
				if !c.Policy.Decide(authz.Request{Principal: c.Who, Permission: changePermission, Resource: scope, Audit: true}).Allowed {
					v.Manage = false
				}
				if !c.Policy.Decide(authz.Request{Principal: c.Who, Permission: "virtual_servers.read", Resource: scope, Audit: true}).Allowed {
					read = false
				}
			}
		}
		if !v.Manage && !(read && (f.Kind != "" || f.ID != "")) && !(own && f.ID != "") {
			continue
		}
		if f.Offset > 0 {
			f.Offset--
			continue
		}
		v.Approve = v.Manage && (!own || c.canSelfApproveChange()) && v.Status == "pending_approval"
		v.Cancel = (own || v.Manage) && (v.Status == "pending_approval" || v.Status == "scheduled")
		if !v.Manage && !read {
			v.Changes = nil
		}
		out = append(out, v)
		if len(out) == 51 {
			break
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if f.ID != "" {
		if len(out) == 0 {
			return nil, apierror.NotFound("change request", f.ID)
		}
		if !decision {
			events, err := t.q.Query(ctx, "SELECT action,actor,created_at,comment,external_reference FROM change_request_events WHERE request_id=$1 ORDER BY seq", f.ID)
			if err != nil {
				return nil, err
			}
			defer events.Close()
			for events.Next() {
				var e ChangeEvent
				if err = events.Scan(&e.Action, &e.Actor, &e.At, &e.Comment, &e.Reference); err != nil {
					return nil, err
				}
				out[0].Events = append(out[0].Events, e)
			}
			if err = events.Err(); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

type Decision struct {
	Action    string `json:"action"`
	Comment   string `json:"comment"`
	Reference string `json:"externalReference"`
	Immediate bool   `json:"confirmImmediate"`
}

func (t *Tx) DecideChange(ctx context.Context, id string, d Decision) (bool, error) {
	vs, err := t.Changes(ctx, ChangeFilter{ID: id}, true)
	if err != nil {
		return false, err
	}
	v := vs[0]
	c, _ := configurationFrom(ctx)
	if !v.Manage && !(v.requester == c.Who && d.Action == "cancel") {
		return false, apierror.Forbidden("not allowed to decide")
	}
	status := map[string]string{"approve": "scheduled", "reject": "rejected", "cancel": "cancelled"}[d.Action]
	if status == "" {
		return false, apierror.Validation([]apierror.FieldError{{Message: "expected approve, reject or cancel"}})
	}
	if d.Action == "approve" && v.requester == c.Who && !c.canSelfApproveChange() {
		return false, apierror.Forbidden("only an SSO platform administrator or the bootstrap token may self-approve")
	}
	if v.Status == status || v.Status == "applied" && status == "scheduled" {
		return false, nil
	}
	if v.Status != "pending_approval" && !(d.Action == "cancel" && v.Cancel) {
		return false, apierror.New(409, "change_closed", "Change closed", "Decision is no longer available")
	}

	var now bool
	if status == "scheduled" {
		if err = t.q.QueryRow(ctx, "SELECT clock_timestamp()>=$1", v.ApplyAt).Scan(&now); err != nil {
			return false, err
		}
		if now && !d.Immediate {
			return false, apierror.New(409, "apply_time_passed", "Scheduled time has passed", "Confirm immediate application")
		}
	}
	_, err = t.q.Exec(ctx, `UPDATE change_requests SET status=$2,payload=CASE WHEN $2='scheduled' THEN payload END WHERE id=$1`, id, status)
	if err != nil {
		return false, err
	}
	return now, t.changeEvent(ctx, id, d.Action, t.history.request.Actor.Name, c.Who, d.Comment, d.Reference)
}
func (s *Store) DueChanges(ctx context.Context) ([]string, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id::text FROM change_requests WHERE status='scheduled' AND apply_at<=now() ORDER BY apply_at,id LIMIT 32")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
func (s *Store) LoadChange(ctx context.Context, id string, w *ChangeWrite, payload any) error {
	var raw []byte
	err := s.Pool.QueryRow(ctx, "SELECT kind,slug,payload FROM change_requests WHERE id=$1 AND status='scheduled' AND apply_at<=now()", id).Scan(&w.Kind, &w.Slug, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrChangeSkipped
	}
	if err != nil {
		return err
	}
	body, err := s.Box.OpenBound(raw, id, "change-request")
	if err != nil {
		return err
	}
	w.Execute = id
	return json.Unmarshal(body, payload)
}
func (s *Store) ChangeFailure(ctx context.Context, id string, permanent bool) error {
	_, err := s.Pool.Exec(ctx, `WITH failed AS (UPDATE change_requests SET attempts=attempts+1,status=CASE WHEN $2 OR attempts>=2 THEN 'failed' ELSE status END,payload=CASE WHEN $2 OR attempts>=2 THEN NULL ELSE payload END WHERE id=$1 AND status='scheduled' RETURNING id,status)
 INSERT INTO change_request_events(request_id,actor,identity_key,action,comment) SELECT id,'scheduler','{}',CASE WHEN status='failed' THEN 'failed' ELSE 'retry' END,'Could not apply change. Check permissions, resource version and dependencies.' FROM failed`, id, permanent)
	return err
}

type Impact struct {
	Slug    string `json:"slug"`
	Project string `json:"project"`
	Tools   int    `json:"tools"`
}

func (t *Tx) Impact(ctx context.Context, slug string) ([]Impact, error) {
	c, _ := configurationFrom(ctx)
	u, found, err := t.configurationResource(ctx, "upstream", slug)
	if err != nil {
		return nil, err
	}
	if !found || c.require("upstreams.read", u) != nil && c.require(changePermission, u) != nil {
		return nil, apierror.Forbidden("upstream read required")
	}
	rows, err := t.q.Query(ctx, `SELECT v.slug,p.slug,count(DISTINCT vt.position) FROM virtual_servers v JOIN projects p ON p.id=v.project_id
 LEFT JOIN virtual_server_tools vt ON vt.virtual_server_id=v.id AND (vt.upstream_id=$1 OR EXISTS (SELECT FROM composite_dependencies d WHERE d.upstream_id=vt.upstream_id AND d.tool=vt.tool_name AND d.target_id=$1))
 WHERE vt.virtual_server_id IS NOT NULL OR EXISTS(SELECT FROM virtual_catalog vc WHERE vc.virtual_server_id=v.id AND vc.upstream_id=$1)
 GROUP BY v.slug,p.slug ORDER BY v.slug`, u.ID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Impact])
	if err != nil {
		return nil, err
	}
	slugs := []string{}
	for _, i := range list {
		slugs = append(slugs, i.Slug)
	}
	resources, err := t.configurationResources(ctx, "virtual_server", slugs)
	if err != nil {
		return nil, err
	}
	out := []Impact{}
	for _, i := range list {
		if c.require("virtual_servers.read", resources[i.Slug]) == nil {
			out = append(out, i)
		}
	}
	return out, nil
}

func isDryRun(ctx context.Context) bool {
	c, ok := configurationFrom(ctx)
	return ok && c.Operation.DryRun
}
