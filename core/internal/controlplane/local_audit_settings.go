package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/store"
)

type localAuditDocument struct {
	Capture   *audit.LocalCapture `json:"capture,omitempty"`
	Global    *audit.Capture      `json:"global,omitempty"`
	ToolNames []string            `json:"toolNames,omitempty"`
	Revision  int64               `json:"revision"`
	Rules     []audit.Rule        `json:"rules"`
}

func localAuditRules(settings audit.Settings, kind, slug string) []audit.Rule {
	rules := settings.Upstreams[slug]
	if kind == "virtual_server" {
		rules = settings.VirtualServers[slug]
	}
	return append([]audit.Rule{}, rules...)
}
func setLocalAuditRules(settings *audit.Settings, kind, slug string, rules []audit.Rule) {
	if kind == "virtual_server" {
		settings.VirtualServers[slug] = rules
	} else {
		settings.Upstreams[slug] = rules
	}
}
func localSettingsConflict(err error) error {
	if errors.Is(err, store.ErrAuditSettingsConflict) {
		return apierror.New(409, "revision_conflict", "Settings changed", "Reload local audit settings before continuing")
	}
	return err
}
func (s *Server) localAuditSettings(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	kind := "upstream"
	scope := "upstream"
	if r.Pattern == "GET /api/v1/virtual-servers/{slug}/audit-settings" || r.Pattern == "PUT /api/v1/virtual-servers/{slug}/audit-settings" || r.Pattern == "POST /api/v1/virtual-servers/{slug}/audit-settings/preview" {
		kind = "virtual_server"
		scope = "virtual"
	}
	slug := r.PathValue("slug")
	document := func(s audit.Settings, id string, names []string) localAuditDocument {
		c, g := s.Local[id], s.Scopes[scope]
		return localAuditDocument{&c, &g, names, s.Revision, localAuditRules(s, kind, slug)}
	}
	if r.Method == "GET" {
		settings, err := s.Store.Reader().AuditSettings(r.Context())
		if err != nil {
			return err
		}
		id, names, err := s.Store.Reader().LocalTarget(r.Context(), kind, slug)
		if err != nil {
			return err
		}
		return writeJSON(w, 200, document(settings, id, names))
	}
	if r.Method == "POST" {
		var body struct {
			Revision  int64           `json:"revision"`
			Rules     []audit.Rule    `json:"rules"`
			Direction string          `json:"direction"`
			Payload   json.RawMessage `json:"payload"`
		}
		if err := decode(r, &body); err != nil {
			return err
		}
		if body.Revision <= 0 || body.Rules == nil || len(body.Payload) == 0 {
			return apierror.New(422, "invalid_audit_settings", "Invalid preview", "revision, rules array and payload are required")
		}
		return s.Store.ConfigurationRead(r.Context(), func(ctx context.Context) error {
			settings, err := s.Store.Reader().AuditSettings(ctx)
			if err != nil {
				return err
			}
			if settings.Revision != body.Revision {
				return localSettingsConflict(store.ErrAuditSettingsConflict)
			}
			setLocalAuditRules(&settings, kind, slug, body.Rules)
			if err := settings.Validate(); err != nil {
				return apierror.New(422, "invalid_audit_settings", "Invalid local rules", err.Error())
			}
			vs, up := "", ""
			if kind == "virtual_server" {
				vs = slug
			} else {
				up = slug
			}
			preview, err := audit.PreviewPayload(settings, scope, body.Direction, vs, up, body.Payload)
			if err != nil {
				return apierror.New(422, "audit_preview_failed", "Preview failed", err.Error())
			}
			return writeJSON(w, 200, preview)
		})
	}
	var body localAuditDocument
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Revision <= 0 || body.Rules == nil {
		return apierror.New(422, "invalid_audit_settings", "Invalid local settings", "revision and rules array are required")
	}
	var saved localAuditDocument
	err := s.Store.Do(r.Context(), func(tx *store.Tx) error {
		settings, err := tx.AuditSettings(r.Context())
		if err != nil {
			return err
		}
		if settings.Revision != body.Revision {
			return store.ErrAuditSettingsConflict
		}
		setLocalAuditRules(&settings, kind, slug, body.Rules)
		if err := settings.Validate(); err != nil {
			return apierror.New(422, "invalid_audit_settings", "Invalid local rules", err.Error())
		}
		id, names, err := tx.LocalTarget(r.Context(), kind, slug)
		if err != nil {
			return err
		}
		if c := body.Capture; c != nil {
			invalid := apierror.New(422, "invalid_audit_settings", "Invalid capture selection", "Select available tools on this upstream or server-wide directions on a virtual server")
			if scope == "virtual" && len(c.Tools) > 0 || scope == "upstream" && c.Server != (audit.Capture{}) {
				return invalid
			}
			known := map[string]bool{}
			for _, n := range names {
				known[n] = true
			}
			for n, v := range c.Tools {
				old := settings.Local[id].Tools[n]
				if !known[n] && v.Limit(old) != v {
					return invalid
				}
				if v == (audit.Capture{}) {
					delete(c.Tools, n)
				}
			}
			settings.Local[id] = *c
		}
		tx.WatchLocalAudit(r.Context(), kind, slug)
		if err := tx.SaveLocalSettings(r.Context(), settings, body.Revision); err != nil {
			return err
		}
		saved = document(settings, id, names)
		saved.Revision++
		return nil
	})
	if err != nil {
		return localSettingsConflict(err)
	}
	return writeJSON(w, 200, saved)
}
