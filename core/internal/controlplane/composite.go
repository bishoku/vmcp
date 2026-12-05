package controlplane

import (
	"encoding/json"
	"net/http"

	"github.com/bishoku/vmcp/core/internal/store"
)

func (s *Server) newCompositeOptions(w http.ResponseWriter, r *http.Request) error {
	items, err := s.Store.Reader().NewPluginOptions(r.Context(), r.URL.Query().Get("ownerTeam"))
	if err != nil {
		return err
	}
	out := map[string]any{"items": items}
	if r.URL.Query().Get("targets") == "true" {
		targets, err := s.Store.Reader().CompositeTargetOptions(r.Context(), "", r.URL.Query().Get("ownerTeam"))
		if err != nil {
			return err
		}
		out["targets"] = targets
	}
	return writeJSON(w, 200, out)
}

func (s *Server) compositeUpstream(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	slug := r.PathValue("slug")
	if r.Method == http.MethodGet {
		draft, err := s.Store.Reader().Composite(ctx, slug)
		if err != nil {
			return err
		}
		setETag(w, draft.Version)
		return writeJSON(w, 200, draft)
	}
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return err
	}
	var d store.CompositeDefinition
	if !pluginJSON(raw, &d) {
		return pluginError("invalid or ambiguous composite definition")
	}
	var match *int64
	if r.Method == http.MethodPut {
		if d.Slug != slug {
			return pluginError("slug must match the URL")
		}
		version, err := requiredAuthorizationMatch(r)
		if err != nil {
			return err
		}
		match = &version
	}
	var draft store.CompositeDraft
	if err := s.Store.Do(ctx, func(tx *store.Tx) error {
		var err error
		draft, err = tx.SaveComposite(ctx, d, match)
		return err
	}); err != nil {
		return err
	}
	setETag(w, draft.Version)
	s.setRevision(w, r)
	status := http.StatusOK
	if match == nil {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/v1/composite-upstreams/"+d.Slug)
	}
	return writeJSON(w, status, draft)
}
