package controlplane

import (
	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/store"
	"net/http"
	"strconv"
	"strings"
)

func (s *Server) teams(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		v, err := s.Store.Reader().ListTeams(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, 200, map[string]any{"items": v})
	}
	var v store.Team
	if err := decode(r, &v); err != nil {
		return err
	}
	if err := s.Store.Do(r.Context(), func(t *store.Tx) error { return t.PutTeam(r.Context(), v) }); err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) projects(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		v, err := s.Store.Reader().ListProjects(r.Context())
		if err != nil {
			return err
		}
		return writeJSON(w, 200, map[string]any{"items": v})
	}
	var v store.Project
	if err := decode(r, &v); err != nil {
		return err
	}
	if err := s.Store.Do(r.Context(), func(t *store.Tx) error { return t.PutProject(r.Context(), v) }); err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) toolGrants(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		f := store.GrantFilter{Queue: q.Get("queue"), Upstream: q.Get("upstream"), Server: q.Get("server"), Search: strings.TrimSpace(q.Get("q")), Status: q.Get("status")}
		if q.Get("summary") == "pending" {
			counts, err := s.Store.Reader().PendingToolGrants(r.Context(), f.Upstream)
			if err != nil {
				return err
			}
			return writeJSON(w, 200, map[string]any{"pending": counts})
		}
		invalid := func(field string) error {
			return apierror.Validation([]apierror.FieldError{{Message: "invalid tool access " + field}})
		}
		if f.Queue != "" && f.Queue != "review" && f.Queue != "outgoing" {
			return invalid("queue")
		}
		switch f.Status {
		case "", "pending", "approved", "rejected", "revoked":
		default:
			return invalid("status")
		}
		if q.Has("limit") || q.Has("offset") {
			f.Limit = 50
			var err error
			if q.Has("limit") {
				f.Limit, err = strconv.Atoi(q.Get("limit"))
				if err != nil || f.Limit < 1 || f.Limit > 200 {
					return invalid("limit")
				}
			}
			if q.Has("offset") {
				f.Offset, err = strconv.Atoi(q.Get("offset"))
				if err != nil || f.Offset < 0 {
					return invalid("offset")
				}
			}
		}
		page, err := s.Store.Reader().SearchToolGrants(r.Context(), f)
		if err != nil {
			return err
		}
		if f.Limit == 0 {
			return writeJSON(w, 200, map[string]any{"items": page.Items})
		}
		return writeJSON(w, 200, page)
	}
	var v store.ToolGrant
	if err := decode(r, &v); err != nil {
		return err
	}
	if err := s.Store.Do(r.Context(), func(t *store.Tx) error { return t.PutToolGrant(r.Context(), v) }); err != nil {
		return err
	}
	return writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) toolCatalog(w http.ResponseWriter, r *http.Request) error {
	limit, after, _, err := pageParams(r)
	if err != nil {
		return err
	}
	v, more, err := s.Store.Reader().ToolCatalog(r.Context(), after, limit)
	if err != nil {
		return err
	}
	var next *string
	if more {
		last := v[len(v)-1]
		next = cursorFor(last.Upstream + "/" + last.Name)
	}
	return writeJSON(w, 200, map[string]any{"items": v, "nextCursor": next})
}

func (s *Server) bulkToolGrants(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []store.ToolGrant `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	result, err := s.Store.BulkToolGrants(r.Context(), body.Items)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, result)
}

func (s *Server) deleteOwnership(kind string) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		match := r.Header.Get("If-Match")
		if match == "" || match == "*" {
			return apierror.New(http.StatusPreconditionRequired, "precondition_required", "Precondition required", "Supply the quoted etag from the selected "+kind+" in If-Match.")
		}
		if len(r.Header.Values("If-Match")) != 1 || len(match) < 3 || match[0] != '"' || match[len(match)-1] != '"' {
			return apierror.PreconditionFailed()
		}
		if err := s.Store.Do(r.Context(), func(tx *store.Tx) error {
			return tx.DeleteOwnership(r.Context(), kind, r.PathValue("slug"), match[1:len(match)-1])
		}); err != nil {
			return err
		}
		s.setRevision(w, r)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}
