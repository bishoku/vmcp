package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/store"
)

// Explicit inventory. Unknown routes/actions never acquire a generic update or
// read permission simply because their method or path resembles a known route.
func configurationOperation(r *http.Request) (store.ConfigurationOperation, bool) {
	op := store.ConfigurationOperation{Slug: r.PathValue("slug")}
	switch r.Pattern {
	case "GET /api/v1/change-requests", "GET /api/v1/change-requests/{id}", "POST /api/v1/change-requests/{id}/decision", "GET /api/v1/upstreams/{slug}/impact":
		op.Family = "self"
		return op, true
	}
	method, path, _ := strings.Cut(r.Pattern, " ")
	path = strings.TrimPrefix(path, "/api/v1/")
	parts := strings.Split(path, "/")
	family := parts[0]
	switch family {
	case "certificates":
		op.Family = "certificates"
		switch path {
		case "certificates":
			return op, method == "GET" || method == "POST"
		case "certificates/expiry":
			return op, method == "GET"
		case "certificates/inspect", "certificates/preview", "certificates/preview-chain", "certificates/import":
			return op, method == "POST"
		case "certificates/{id}":
			return op, method == "PUT" || method == "DELETE"
		}
		return op, false
	// Schema checks evaluate only caller-supplied data and access no saved resource.
	case "configuration-access", "rest-schema-checks", "rest-imports", "local-tool-preview", "regex-preview":
		op.Family = "self"
		return op, method == "POST"
	case "me":
		op.Family = "self"
		return op, r.Pattern == "GET /api/v1/me" || permissionInspection(r.Pattern)
	case "info", "openapi.json", "openapi.yaml":
		op.Family = "platform"
		op.Action = "info.read"
		return op, method == "GET"
	case "upstreams", "virtual-servers", "agent-keys", "identity-bindings", "admin-tokens", "teams", "projects", "tool-grants":
		names := map[string]string{"virtual-servers": "virtual_servers", "agent-keys": "agent_keys", "identity-bindings": "identity_bindings", "admin-tokens": "control_tokens", "tool-grants": "tool_grants"}
		op.Family = family
		if name := names[family]; name != "" {
			op.Family = name
		}
		verbs := map[string]string{"GET": "read", "POST": "create", "PUT": "replace", "PATCH": "update", "DELETE": "delete"}
		op.Verb = verbs[method]
		if (family == "upstreams" || family == "virtual-servers") && len(parts) >= 3 && parts[2] == "audit-settings" {
			op.Family = "audit_local"
			op.ResourceKind = "upstream"
			if family == "virtual-servers" {
				op.ResourceKind = "virtual_server"
			}
			if len(parts) == 3 && method == "GET" {
				op.Verb = "read"
				return op, true
			}
			if len(parts) == 3 && method == "PUT" {
				op.Verb = "update"
				return op, true
			}
			if len(parts) == 4 && parts[3] == "preview" && method == "POST" {
				op.Action = "preview"
				return op, true
			}
			return op, false
		}
		if r.Pattern == "GET /api/v1/virtual-servers/{slug}/tools/{tool}" {
			return op, true
		}
		if len(parts) > 2 {
			op.Action = parts[2]
			if method != "GET" {
				op.Verb = "action"
			}
			if family == "upstreams" {
				switch parts[2] {
				case "invocation-security":
					if len(parts) != 3 || (method != "GET" && method != "PUT") {
						return op, false
					}
					op.Action = "invocation_security.read"
					if method == "PUT" {
						op.Action = "invocation_security.manage"
					}
				case "rest-quota":
					if len(parts) != 3 || (method != "GET" && method != "PUT") {
						return op, false
					}
					op.Action = "read"
					if method == "PUT" {
						op.Action = "connection.update"
					}
				case "plugin-options":
					if len(parts) != 3 || method != "GET" {
						return op, false
					}
					op.Action = "connection.update"
				case "tools", "catalog":
					op.Action = "catalog.read"
				case "refresh-tools":
					op.Action = "catalog.refresh"
				case "connection-test":
					op.Action = "test"
				case "rest":
					switch r.PathValue("action") {
					case "preview", "test":
						op.Action = "rest.execute"
					default:
						return op, false
					}
				case "mock":
					action := r.PathValue("action")
					if len(parts) > 3 && parts[3] == "status" {
						action = "status"
					}
					switch action {
					case "status":
						op.Action = "mock.read"
					case "sync":
						op.Action = "mock.sync"
					default:
						return op, false
					}
				default:
					return op, false
				}
			} else if !((family == "agent-keys" || family == "admin-tokens") && (op.Action == "rotate" || op.Action == "revoke")) {
				return op, false
			}
		} else if len(parts) == 2 && parts[1] != "{slug}" {
			if family == "identity-bindings" && parts[1] == "evaluate" {
				op.Action = "evaluate"
				op.Verb = "action"
			} else if family == "tool-grants" && parts[1] == "bulk" {
				op.Action = "bulk"
				op.Verb = "action"
			} else {
				return op, false
			}
		}
		return op, op.Verb != ""
	case "tool-catalog":
		op.Family = "tool_catalog"
		op.Verb = "read"
		return op, r.Pattern == "GET /api/v1/tool-catalog" || r.Pattern == metadataRequirementsRoute
	case "connection-tests":
		op.Family = "connections"
		op.Action = "test_unsaved"
		return op, method == "POST"

	case "mock-provider":
		op.Family = "mock.provider"
		op.Verb = "read"
		return op, method == "GET"
	case "revocations":
		if len(parts) != 2 {
			return op, false
		}
		if parts[1] == "jwts" {
			op.Family = "runtime_jwts"
		} else if parts[1] == "sessions" {
			op.Family = "sessions"
		} else {
			return op, false
		}
		op.Action = "revoke"
		return op, method == "POST"
	case "invocation-security":
		op.Family = "invocation_security"
		if method == "GET" {
			op.Action = "read"
		} else if method == "PUT" {
			op.Action = "manage"
		} else {
			return op, false
		}
		return op, len(parts) == 1 || (len(parts) == 2 && parts[1] == "shared-services")
	case "composite-options":
		op.Family = "composite"
		op.Verb = "options"
		op.Body = map[string]any{"ownerteam": r.URL.Query().Get("ownerTeam")}
		return op, r.Pattern == "GET /api/v1/composite-options"
	case "composite-upstreams":
		op.Family = "composite"
		op.Verb = map[string]string{"POST /api/v1/composite-upstreams": "create", "GET /api/v1/composite-upstreams/{slug}": "read", "PUT /api/v1/composite-upstreams/{slug}": "update"}[r.Pattern]
		return op, op.Verb != ""
	case "plugins":
		op.Family = "plugins"
		return op, pluginRoute(r)
	case "admission-settings":
		op.Family = "admission"
		if method == "GET" {
			op.Action = "read"
		} else if method == "PUT" {
			op.Action = "update"
		} else {
			return op, false
		}
		return op, len(parts) == 1
	case "audit-settings":
		op.Family = "audit"
		if method == "GET" {
			op.Action = "settings.read"
		} else if method == "PUT" {
			op.Action = "settings.update"
		} else {
			return op, false
		}
		return op, true
	case "audit-preview":
		op.Family = "audit"
		op.Action = "redaction.preview"
		return op, method == "POST"
	case "audit-status":
		op.Family = "audit"
		op.Action = "status.read"
		return op, method == "GET"
	case "omni":
		op.Family = "omni"
		if len(parts) == 1 {
			op.Action = "status.read"
			return op, method == "GET"
		}
		if len(parts) == 2 && (parts[1] == "preview" || parts[1] == "reindex") {
			op.Action = parts[1]
			return op, method == "POST"
		}
	case "export":
		op.Family = "config"
		op.Action = "export"
		return op, method == "GET"
	case "apply":
		op.Family = "config"
		op.Action = "apply"
		op.Prune = queryBool(r, "prune", false)
		op.DryRun = queryBool(r, "dryRun", false)
		op.Refresh = queryBool(r, "refreshTools", true)
		return op, method == "POST"
	}
	return op, false
}
func configurationBody(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("configuration body must be an object")
	}
	body := map[string]any{}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name := strings.ToLower(key.(string))
		if _, exists := body[name]; exists {
			return nil, fmt.Errorf("duplicate or ambiguous configuration field")
		}
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		body[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after configuration body")
	}
	return body, nil
}
func (s *Server) prepareConfiguration(r *http.Request, p *principal) (*http.Request, bool, error) {
	if authorizationManagementRoute(r) || auditPolicyRoute(r) {
		return r, false, nil
	}
	admission, err := s.Store.ConfigurationAuthorization(r.Context())
	if err != nil {
		return r, false, apierror.New(503, "authorization_unavailable", "Authorization unavailable", "Configuration policy could not be verified")
	}
	// Explicit platform administrator grants do not upgrade custom roles by slug.
	policy := (payloadPolicy{Policy: admission.Policy}).effective(p)
	op, known := configurationOperation(r)
	op.GlobalAdmin = p.Role == "admin"
	var decision error
	if !known {
		decision = apierror.Forbidden("configuration route has no registered permission")
	}
	// Plugin uploads are bounded multipart streams. Their authorization depends
	// only on the authenticated administrator, never on client-supplied fields.
	if decision == nil && op.Family != "plugins" && r.Method != "GET" && r.Method != "HEAD" && r.Method != "DELETE" {
		raw, readErr := io.ReadAll(io.LimitReader(r.Body, requestBodyLimit(r)+1))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if readErr != nil || int64(len(raw)) > requestBodyLimit(r) {
			decision = apierror.Validation([]apierror.FieldError{{Message: "configuration body exceeds limit"}})
		} else {
			op.Body, err = configurationBody(raw)
			if err != nil {
				decision = apierror.Validation([]apierror.FieldError{{Message: "invalid or ambiguous configuration JSON"}})
			}
		}
	}
	// Permission inspection runs directly inside ConfigurationRead, which
	// validates the self operation before dispatch. Other routes need the
	// early decision for denial auditing as well as the snapshot check.
	if decision == nil && !(permissionInspection(r.Pattern) && op.Family == "self") {
		decision = admission.Check(r.Context(), policy, payloadPrincipal(p), op)
	}
	if decision != nil {
		return r, false, decision
	}
	return r.WithContext(store.WithConfigurationPolicy(r.Context(), policy, payloadPrincipal(p), op)), true, nil
}
