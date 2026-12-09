package controlplane

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/jackc/pgx/v5"
)

// The /access/ namespace requires the authenticated platform admin role in wrap.
func (s *Server) managementHistory(w http.ResponseWriter, r *http.Request) error {
	invalid := apierror.New(400, "invalid_filter", "Invalid history query", "Check the identifier, dates and pagination.")
	if raw := r.PathValue("id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			return invalid
		}
		c, err := s.Store.ManagementDetail(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierror.New(404, "not_found", "Change not found", "No matching change.")
		}
		if err != nil {
			return err
		}
		return writeJSON(w, 200, c)
	}
	q := r.URL.Query()
	f := store.ManagementFilter{Slug: q.Get("slug"), ActorKey: q.Get("actor"), ResourceType: q.Get("type"), ResourceID: q.Get("resource"), Action: q.Get("action"), OperationID: q.Get("operation")}
	for k, dst := range map[string]*int64{"offset": &f.Offset, "through": &f.Through} {
		if v := q.Get(k); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return invalid
			}
			*dst = n
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 50 {
			return invalid
		}
		f.Limit = n
	}
	for k, dst := range map[string]**time.Time{"from": &f.From, "until": &f.Until} {
		if v := q.Get(k); v != "" {
			d, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return invalid
			}
			*dst = &d
		}
	}
	if f.OperationID != "" && !audit.ValidID(f.OperationID) {
		return invalid
	}
	if f.From != nil && f.Until != nil && !f.From.Before(*f.Until) {
		return invalid
	}
	page, err := s.Store.ManagementHistory(r.Context(), f)
	if err != nil {
		return err
	}
	return writeJSON(w, 200, page)
}
