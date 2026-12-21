package controlplane

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/oidc"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/jackc/pgx/v5"
)

// Only explicitly supported definition writes may be replayed. Store no bearer
// token, cookie, or arbitrary request headers.
type changeCommand struct {
	Pattern, Match string
	Force          bool
	Body           []byte
	Actor          principal
}

func (s *Server) changeHandler(pattern string) handlerFunc {
	return map[string]handlerFunc{
		"POST /api/v1/upstreams":                           s.createUpstream,
		"PUT /api/v1/upstreams/{slug}":                     s.putUpstream,
		"PATCH /api/v1/upstreams/{slug}":                   s.patchUpstream,
		"DELETE /api/v1/upstreams/{slug}":                  s.deleteUpstream,
		"POST /api/v1/virtual-servers":                     s.createVirtualServer,
		"PUT /api/v1/virtual-servers/{slug}":               s.putVirtualServer,
		"PATCH /api/v1/virtual-servers/{slug}":             s.patchVirtualServer,
		"DELETE /api/v1/virtual-servers/{slug}":            s.deleteVirtualServer,
		"POST /api/v1/composite-upstreams":                 s.compositeUpstream,
		"PUT /api/v1/composite-upstreams/{slug}":           s.compositeUpstream,
		"PUT /api/v1/upstreams/{slug}/rest-quota":          s.restQuota,
		"PUT /api/v1/upstreams/{slug}/invocation-security": s.upstreamInvocationSecurity,
	}[pattern]
}

type discardResponse struct{ header http.Header }

func (d discardResponse) Header() http.Header       { return d.header }
func (discardResponse) WriteHeader(int)             {}
func (discardResponse) Write(p []byte) (int, error) { return len(p), nil }
func (s *Server) submitChange(w http.ResponseWriter, r *http.Request) error {
	if !s.Store.ChangeManagement {
		return apierror.New(409, "change_disabled", "Change management disabled", "Reload to confirm direct changes.")
	}
	p := r.Context().Value(principalKey{}).(*principal)
	body, err := io.ReadAll(io.LimitReader(r.Body, requestBodyLimit(r)+1))
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	change := store.ChangeWrite{Preview: r.Header.Get("X-VMCP-Change-Preview") == "true"}
	change.Kind = "upstream"
	if strings.Contains(r.Pattern, "/virtual-servers") {
		change.Kind = "virtual_server"
	}
	change.Slug = r.PathValue("slug")
	if change.Slug == "" {
		var target struct{ Slug string }
		if json.Unmarshal(body, &target) == nil {
			change.Slug = target.Slug
		}
	}
	if !change.Preview {
		reason, e := base64.StdEncoding.DecodeString(r.Header.Get("X-VMCP-Change-Reason"))
		change.Reason = strings.TrimSpace(string(reason))
		change.ApplyAt, err = time.Parse(time.RFC3339, r.Header.Get("X-VMCP-Apply-At"))
		if e != nil || !utf8.Valid(reason) || strings.ContainsRune(change.Reason, 0) || change.Reason == "" || len(reason) > 4096 || err != nil || change.ApplyAt.IsZero() {
			return apierror.Validation([]apierror.FieldError{{Message: "Provide a change reason and scheduled date and time with time zone."}})
		}
		change.Payload, err = json.Marshal(changeCommand{Pattern: r.Pattern, Match: r.Header.Get("If-Match"), Force: queryBool(r, "force", false), Body: body, Actor: *p})
		if err != nil {
			return err
		}
	}
	if err = s.changeHandler(r.Pattern)(discardResponse{make(http.Header)}, r.WithContext(store.WithChange(r.Context(), &change))); err != nil {
		return err
	}
	if change.Preview {
		return writeJSON(w, 200, change.Change)
	}
	w.Header().Set("Location", "/api/v1/change-requests/"+change.ID)
	return writeJSON(w, 202, change.Change)
}
func (s *Server) changes(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	q := r.URL.Query()
	id := r.PathValue("id")
	if id != "" && !audit.ValidID(id) {
		return apierror.NotFound("change request", id)
	}
	if r.Method == "POST" {
		var d store.Decision
		if err := decode(r, &d); err != nil {
			return err
		}
		var now bool
		if err := s.Store.Do(ctx, func(t *store.Tx) error {
			var err error
			now, err = t.DecideChange(ctx, id, d)
			return err
		}); err != nil {
			return err
		}
		if now {
			s.executeChange(ctx, id)
		}
		return writeJSON(w, 200, map[string]string{"id": id})
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	f := store.ChangeFilter{ID: id, Kind: q.Get("kind"), Slug: q.Get("slug"), Status: q.Get("status"), Offset: offset}
	if id != "" {
		f = store.ChangeFilter{ID: id}
	}
	list, err := s.Store.Reader().Changes(ctx, f, false)
	if err != nil {
		return err
	}
	if id != "" {
		return writeJSON(w, 200, list[0])
	}
	more := len(list) > 50
	if more {
		list = list[:50]
	}
	return writeJSON(w, 200, map[string]any{"items": list, "more": more})
}
func (s *Server) changeImpact(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Store.Reader().Impact(r.Context(), r.PathValue("slug"))
	if err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]any{"items": list})
}
func (s *Server) RunChanges(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ApplyDueChanges(ctx)
		}
	}
}
func (s *Server) ApplyDueChanges(ctx context.Context) {
	ids, err := s.Store.DueChanges(ctx)
	if err != nil {
		if s.Log != nil && ctx.Err() == nil {
			s.Log.Warn("change scan failed")
		}
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		s.executeChange(ctx, id)
	}
}
func (s *Server) executeChange(parent context.Context, id string) {
	// Never inherit the approver's policy, session or audit transaction.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	err := s.applyChange(ctx, id)
	if err == nil || errors.Is(err, store.ErrChangeSkipped) || parent.Err() != nil {
		return
	}
	var problem *apierror.Error
	permanent := errors.As(err, &problem) && problem.Status < 500
	if s.Log != nil {
		s.Log.Warn("change application failed", "request", id, "permanent", permanent)
	}
	outcome, done := context.WithTimeout(parent, 5*time.Second)
	defer done()
	if err = s.Store.ChangeFailure(outcome, id, permanent); err != nil && s.Log != nil {
		s.Log.Error("change failure could not be recorded", "request", id)
	}
}
func (s *Server) applyChange(ctx context.Context, id string) error {
	var cmd changeCommand
	var change store.ChangeWrite
	if err := s.Store.LoadChange(ctx, id, &change, &cmd); err != nil {
		return err
	}
	h := s.changeHandler(cmd.Pattern)
	if h == nil {
		return apierror.Forbidden("unsupported change")
	}
	p := cmd.Actor
	switch p.Via {
	case "admin-token":
		var role string
		err := s.Store.Pool.QueryRow(ctx, "SELECT scope FROM admin_tokens WHERE id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())", p.ID).Scan(&role)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || (role == "admin") != (p.Role == "admin") {
			return apierror.Forbidden("requester token is no longer valid")
		}
	case "bootstrap-token":
		if s.AdminToken == "" {
			return apierror.Forbidden("bootstrap token disabled")
		}
	case "oidc":
		if s.OIDC == nil || s.OIDC.Issuer() != p.Issuer {
			return apierror.Forbidden("requester issuer unavailable")
		}
		// Re-evaluate mappings from a current verified session, never persisted request claims.
		p.ClaimsFresh = false
		var sid string
		err := s.Store.Pool.QueryRow(ctx, `SELECT id FROM browser_sessions WHERE issuer=$1 AND subject=$2 AND model_version=1 AND revoked_at IS NULL AND expires_at>now() ORDER BY expires_at DESC LIMIT 1`, p.Issuer, p.Subject).Scan(&sid)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if sid != "" {
			session, ok, err := (oidc.PostgresSessions{Pool: s.Store.Pool, Box: s.Store.Box, Issuer: p.Issuer}).LoadSession(ctx, sid, p.Issuer)
			if err != nil {
				return err
			}
			if !ok || session.Subject != p.Subject {
				return apierror.Forbidden("requester unavailable")
			}
			if session.ClaimsExpire.After(time.Now()) && s.OIDC.ClaimSessionsEnabled() {
				p.Claims = session.Claims
				p.ClaimsFresh = true
			}
			if session.GroupsExpire.After(time.Now()) {
				p.Groups = session.Groups
			}
			if p.Role == "admin" && session.Role != "admin" {
				return apierror.Forbidden("requester role changed")
			}
		} else if p.Role == "admin" {
			return apierror.Forbidden("cannot verify requester administrator role")
		}
	default:
		return apierror.Forbidden("unknown requester")
	}
	method, path, _ := strings.Cut(cmd.Pattern, " ")
	path = strings.ReplaceAll(path, "{slug}", change.Slug)
	if cmd.Force {
		path += "?force=true"
	}
	r, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(cmd.Body))
	if err != nil {
		return err
	}
	r.Pattern = cmd.Pattern
	if method != "POST" {
		r.SetPathValue("slug", change.Slug)
	}
	if cmd.Match != "" {
		r.Header.Set("If-Match", cmd.Match)
	}
	r, _, err = s.prepareConfiguration(r, &p)
	if err != nil {
		return err
	}
	ctx = store.WithAccess(r.Context(), store.Access{Role: "admin", Issuer: p.Issuer, Groups: p.Groups, Actor: p.ID, Write: true})
	ctx = store.WithManagementActor(ctx, store.ManagementActor{Type: p.Via, ID: p.ID, Name: p.Name, Issuer: p.Issuer, Subject: p.Subject}, cmd.Pattern)
	ctx = context.WithValue(ctx, principalKey{}, &p)
	return h(discardResponse{make(http.Header)}, r.WithContext(store.WithChange(ctx, &change)))
}
