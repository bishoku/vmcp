package controlplane

import (
	"errors"
	"net/http"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/store"
)

// Match registered handlers only. Administrative permission management and
// actual operations must retain their normal audit policy.
func permissionInspection(pattern string) bool {
	switch pattern {
	case "GET /api/v1/me/permissions", "POST /api/v1/me/permissions/resolve", "POST /api/v1/configuration-access":
		return true
	}
	return false
}

func targetFamily(f string) bool {
	switch f {
	case "upstreams", "virtual_servers", "agent_keys", "identity_bindings", "control_tokens", "teams", "projects":
		return true
	}
	return false
}

func (s *Server) myPermissions(w http.ResponseWriter, r *http.Request) error {
	return s.permissionSummary(w, r, "", nil, nil)
}

func (s *Server) resolvePermissions(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Resource string   `json:"resource"`
		Targets  []string `json:"targets"`
		Actions  []string `json:"actions"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	invalid := apierror.Validation([]apierror.FieldError{{Message: "expected a supported resource, valid targets and registered actions (at most 64 decisions)"}})
	if !targetFamily(in.Resource) || len(in.Targets) == 0 || len(in.Actions) == 0 || len(in.Targets)*len(in.Actions) > 64 {
		return invalid
	}
	for _, slug := range in.Targets {
		if !store.ValidSlug(slug) {
			return invalid
		}
	}
	for _, action := range in.Actions {
		id := in.Resource + "." + action
		if action == "ownership.transfer" && (in.Resource == "upstreams" || in.Resource == "virtual_servers" || in.Resource == "projects") {
			id = action
		}
		if _, ok := authz.Lookup(id); !ok {
			return invalid
		}
	}
	return s.permissionSummary(w, r, in.Resource, in.Targets, in.Actions)
}

func (s *Server) permissionSummary(w http.ResponseWriter, r *http.Request, family string, targets, actions []string) error {
	ctx := r.Context()
	policy, who, admin, ok := store.CurrentConfigurationIdentity(ctx)
	if !ok {
		return apierror.Forbidden("configuration identity unavailable")
	}
	result := map[string][]string{}
	reader := s.Store.Reader()
	add := func(key, f, slug, action, id string) error {
		if _, exists := result[key]; !exists {
			result[key] = []string{}
		}
		op := store.ConfigurationOperation{Family: f, Slug: slug, Verb: "read", GlobalAdmin: admin}
		err := reader.ConfigurationPermission(ctx, policy, who, op, id)
		if err == nil {
			result[key] = append(result[key], action)
			return nil
		}
		var problem *apierror.Error
		if errors.As(err, &problem) && (problem.Status == http.StatusForbidden || problem.Status == http.StatusNotFound) {
			return nil
		}
		return err
	}
	readable := map[string]bool{}
	if family == "" {
		// Use exact collection operations for navigation. A grant somewhere in
		// a family does not necessarily permit listing that collection.
		for name, path := range map[string]string{
			"upstreams":           "upstreams",
			"certificates":        "certificates",
			"plugins":             "plugins",
			"virtual_servers":     "virtual-servers",
			"agent_keys":          "agent-keys",
			"identity_bindings":   "identity-bindings",
			"control_tokens":      "admin-tokens",
			"teams":               "teams",
			"projects":            "projects",
			"tool_grants":         "tool-grants",
			"platform":            "info",
			"audit":               "audit-settings",
			"config":              "export",
			"omni":                "omni",
			"tool_catalog":        "tool-catalog",
			"admission":           "admission-settings",
			"invocation_security": "invocation-security",
		} {
			op, known := configurationOperation(&http.Request{Pattern: "GET /api/v1/" + path})
			if !known {
				return apierror.Forbidden("unknown permission collection")
			}
			op.GlobalAdmin = admin
			err := reader.CheckConfiguration(ctx, policy, who, op)
			var problem *apierror.Error
			if err != nil && !(errors.As(err, &problem) && problem.Status == http.StatusForbidden) {
				return err
			}
			readable[name] = err == nil
		}

		for _, permission := range authz.Catalog() {
			f, action, _ := strings.Cut(permission.ID, ".")
			if !targetFamily(f) {
				switch f {
				case "platform", "admission", "invocation_security", "omni", "config", "tool_grants", "tool_catalog", "connections", "rest":
				default:
					continue
				}
			}
			if err := add(f, f, "", action, permission.ID); err != nil {
				return err
			}
		}
	} else {
		if err := reader.PrefetchPermissionTargets(ctx, family, targets); err != nil {
			return err
		}
		for _, slug := range targets {
			for _, action := range actions {
				id := family + "." + action
				if action == "ownership.transfer" {
					id = action
				}
				if err := add(slug, family, slug, action, id); err != nil {
					return err
				}
			}
		}
	}
	return writeJSON(w, 200, map[string]any{"authorizationRevision": policy.Revision, "permissions": result, "readable": readable})
}
