package controlplane

import (
	"net/http"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/store"
)

func (s *Server) restQuota(w http.ResponseWriter, r *http.Request) error {
	ctx, slug := r.Context(), r.PathValue("slug")
	if r.Method == http.MethodGet {
		q, err := s.Store.Reader().RESTQuota(ctx, slug)
		if err != nil {
			return err
		}
		setETag(w, q.Revision)
		return writeJSON(w, 200, q)
	}
	revision, err := requiredAuthorizationMatch(r)
	if err != nil {
		return err
	}
	var body struct {
		UpstreamID string `json:"upstreamId"`
		Concurrent *int   `json:"concurrent"`
		PerMinute  *int   `json:"perMinute"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Concurrent == nil || body.PerMinute == nil {
		return apierror.Validation([]apierror.FieldError{{Message: "concurrent and perMinute are required"}})
	}
	var q store.RESTQuota
	if err := s.Store.Do(ctx, func(tx *store.Tx) error {
		var err error
		q, err = tx.SaveRESTQuota(ctx, slug, body.UpstreamID, revision, restapi.Quota{Concurrent: *body.Concurrent, PerMinute: *body.PerMinute})
		return err
	}); err != nil {
		return err
	}
	setETag(w, q.Revision)
	s.setRevision(w, r)
	return writeJSON(w, 200, q)
}
