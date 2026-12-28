// Package controlplane implements the configuration REST API (see api/openapi.yaml).
package controlplane

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/oidc"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/telemetry"
)

const (
	maxBodyBytes = 1 << 20
	defaultLimit = 50
	maxLimit     = 200
)

// Server is the control plane HTTP API.
type Server struct {
	ManagementMCP       bool
	ManagedCertificates bool
	DiscoveryInterval   time.Duration
	certInspectionOnce  sync.Once
	certInspections     chan struct{}
	AuditMode           string
	Metrics             *telemetry.Registry
	Store               *store.Store
	AdminToken          string
	Version             string
	Log                 *slog.Logger
	TrustedProxies      []netip.Prefix
	// OIDC enables browser sign-in; nil means bearer tokens only.
	OIDC        *oidc.Provider
	auditOnce   sync.Once
	auditor     *audit.Runtime
	auditCancel context.CancelFunc
}

type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handler returns the full HTTP handler (API plus health probes).
func (s *Server) Handler() http.Handler {
	s.certInspectionOnce.Do(func() { s.certInspections = make(chan struct{}, 4) })
	mux := http.NewServeMux()
	if s.ManagementMCP {
		mux.Handle(managementRoute, s.managementHandler())
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.Pool.Ping(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})

	probe := http.NewServeMux()
	api := func(pattern string, h handlerFunc) {
		mux.Handle(pattern, s.wrap(h))
		probe.HandleFunc(pattern, func(_ http.ResponseWriter, r *http.Request) {
			if target, ok := r.Context().Value(configurationProbeKey{}).(*configurationProbe); ok {
				target.operation, target.known = configurationOperation(r)
			}
		})
	}
	api("GET /api/v1/certificates", s.managedCertificates)
	api("GET /api/v1/certificates/expiry", s.managedCertificates)
	api("POST /api/v1/certificates/inspect", s.managedCertificates)
	api("POST /api/v1/certificates/preview-chain", s.managedCertificates)
	api("POST /api/v1/certificates/import", s.managedCertificates)
	api("POST /api/v1/certificates/preview", s.managedCertificates)
	api("POST /api/v1/certificates", s.managedCertificates)
	api("PUT /api/v1/certificates/{id}", s.managedCertificates)
	api("DELETE /api/v1/certificates/{id}", s.managedCertificates)
	api("GET /api/v1/me/permissions", s.myPermissions)
	api("POST /api/v1/me/permissions/resolve", s.resolvePermissions)
	api("POST /api/v1/configuration-access", s.configurationAccess(probe))
	mux.HandleFunc("GET /auth/config", s.authConfig)
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		if s.OIDC == nil {
			http.NotFound(w, r)
			return
		}
		s.OIDC.Login(w, r)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		if s.OIDC == nil {
			http.NotFound(w, r)
			return
		}
		rec := &statusCapture{ResponseWriter: w, status: http.StatusOK, markLogin: s.ManagedCertificates}
		s.OIDC.Callback(rec, r)
		status := "ok"
		reason := ""
		if rec.status >= 400 {
			status = "denied"
			reason = "oidc callback rejected"
		}
		s.auditRecorder().Record(audit.Event{
			RequestID: telemetry.RequestID(r.Context()),
			TraceID:   audit.TraceID(r.Header.Get("traceparent")),
			ActorType: "oidc",
			Issuer:    s.OIDC.Issuer(),
			ClientIP:  s.clientIPString(r),
			Method:    r.Method,
			Action:    "GET /auth/callback",
			Target:    "GET /auth/callback",
			Status:    status,
			Reason:    reason,
		})
	})
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		var sub, iss string
		if s.OIDC != nil {
			if sess, ok := s.OIDC.Session(r); ok {
				sub = sess.Subject
				iss = s.OIDC.Issuer()
			}
			if !s.OIDC.Logout(w, r) {
				return
			}
			s.auditRecorder().Record(audit.Event{
				RequestID: telemetry.RequestID(r.Context()),
				TraceID:   audit.TraceID(r.Header.Get("traceparent")),
				ActorType: "oidc",
				ActorID:   sub,
				Subject:   sub,
				Issuer:    iss,
				ClientIP:  s.clientIPString(r),
				Method:    r.Method,
				Action:    "POST /auth/logout",
				Target:    "POST /auth/logout",
				Status:    "ok",
			})
			if u := s.OIDC.EndSessionURL(); u != "" {
				_ = writeJSON(w, http.StatusOK, map[string]string{"endSessionUrl": u})
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

	api("GET /api/v1/openapi.json", s.getOpenAPI)
	api("GET /api/v1/openapi.yaml", s.getOpenAPI)
	api("GET /api/v1/info", s.getInfo)
	api("GET /api/v1/permissions", s.authorizationPermissions)
	api("GET /api/v1/identity-mappings", s.authorizationMappings)
	api("POST /api/v1/identity-mappings", s.authorizationMappings)
	api("GET /api/v1/identity-mappings/{id}", s.authorizationMappings)
	api("PUT /api/v1/identity-mappings/{id}", s.authorizationMappings)
	api("DELETE /api/v1/identity-mappings/{id}", s.authorizationMappings)
	api("POST /api/v1/access/evaluate", s.evaluateAuthorization)
	api("GET /api/v1/access/status", s.authorizationStatus)
	api("GET /api/v1/access/management-mcp", s.managementSettings)
	api("PUT /api/v1/access/management-mcp", s.managementSettings)
	api("GET /api/v1/access/changes", s.managementHistory)
	api("GET /api/v1/access/changes/{id}", s.managementHistory)
	api("GET /api/v1/role-assignments", s.authorizationAssignments)
	api("POST /api/v1/role-assignments", s.authorizationAssignments)
	api("GET /api/v1/role-assignments/{id}", s.authorizationAssignments)
	api("PUT /api/v1/role-assignments/{id}", s.authorizationAssignments)
	api("DELETE /api/v1/role-assignments/{id}", s.authorizationAssignments)
	api("GET /api/v1/access/scopes", s.authorizationScopeOptions)
	api("GET /api/v1/access/resource-epochs", s.authorizationResourceEpochs)
	api("GET /api/v1/roles", s.authorizationRoles)
	api("POST /api/v1/roles", s.authorizationRoles)
	api("GET /api/v1/roles/{slug}", s.authorizationRoles)
	api("PUT /api/v1/roles/{slug}", s.authorizationRoles)
	api("DELETE /api/v1/roles/{slug}", s.authorizationRoles)
	for _, method := range []string{"GET", "POST"} {
		api(method+" /api/v1/teams", s.teams)
		api(method+" /api/v1/projects", s.projects)
		api(method+" /api/v1/tool-grants", s.toolGrants)
	}
	api("DELETE /api/v1/teams/{slug}", s.deleteOwnership("team"))
	api("DELETE /api/v1/projects/{slug}", s.deleteOwnership("project"))
	api("POST /api/v1/tool-grants/bulk", s.bulkToolGrants)
	api("GET /api/v1/tool-catalog", s.toolCatalog)
	api(metadataRequirementsRoute, s.metadataRequirements)
	api("GET /api/v1/me", s.getMe)

	api("GET /api/v1/mock-provider", s.mockProvider)
	api("GET /api/v1/upstreams/{slug}/mock/status", s.mockAction)
	api("POST /api/v1/upstreams/{slug}/mock/{action}", s.mockAction)
	api("GET /api/v1/change-requests", s.changes)
	api("GET /api/v1/change-requests/{id}", s.changes)
	api("POST /api/v1/change-requests/{id}/decision", s.changes)
	api("GET /api/v1/upstreams/{slug}/impact", s.changeImpact)
	api("GET /api/v1/upstreams", s.listUpstreams)
	api("POST /api/v1/upstreams", s.createUpstream)
	api("GET /api/v1/upstreams/{slug}", s.getUpstream)
	api("PUT /api/v1/upstreams/{slug}", s.putUpstream)
	api("PATCH /api/v1/upstreams/{slug}", s.patchUpstream)
	api("DELETE /api/v1/upstreams/{slug}", s.deleteUpstream)
	api("GET /api/v1/upstreams/{slug}/rest-quota", s.restQuota)
	api("PUT /api/v1/upstreams/{slug}/rest-quota", s.restQuota)
	api("GET /api/v1/upstreams/{slug}/plugin-options", s.pluginOptions)
	api("GET /api/v1/upstreams/{slug}/tools", s.listUpstreamTools)
	api("POST /api/v1/upstreams/{slug}/rest/{action}", s.restOperation)
	api("GET /api/v1/upstreams/{slug}/catalog", s.listUpstreamCatalog)
	api("POST /api/v1/upstreams/{slug}/refresh-tools", s.refreshTools)
	api("POST /api/v1/connection-tests", s.connectionTest)
	api("POST /api/v1/regex-preview", s.previewRegex)
	api("POST /api/v1/local-tool-preview", s.previewLocalTool)
	api("POST /api/v1/rest-schema-checks", s.validateRESTSchemas)
	api("POST /api/v1/rest-imports", s.importREST)
	api("POST /api/v1/upstreams/{slug}/connection-test", s.storedConnectionTest)

	api("GET /api/v1/virtual-servers", s.listVirtualServers)
	api("POST /api/v1/virtual-servers", s.createVirtualServer)
	api("GET /api/v1/virtual-servers/{slug}", s.getVirtualServer)
	api("GET /api/v1/virtual-servers/{slug}/tools/{tool}", s.getSelectedTool)
	api("PUT /api/v1/virtual-servers/{slug}", s.putVirtualServer)
	api("PATCH /api/v1/virtual-servers/{slug}", s.patchVirtualServer)
	api("DELETE /api/v1/virtual-servers/{slug}", s.deleteVirtualServer)

	api("GET /api/v1/agent-keys", s.listAgentKeys)
	api("POST /api/v1/agent-keys", s.createAgentKey)
	api("GET /api/v1/agent-keys/{slug}", s.getAgentKey)
	api("PATCH /api/v1/agent-keys/{slug}", s.patchAgentKey)
	api("DELETE /api/v1/agent-keys/{slug}", s.deleteAgentKey)
	api("POST /api/v1/agent-keys/{slug}/rotate", s.rotateAgentKey)
	api("POST /api/v1/agent-keys/{slug}/revoke", s.revokeAgentKey)

	api("GET /api/v1/identity-bindings", s.listBindings)
	api("POST /api/v1/identity-bindings", s.createBinding)
	api("POST /api/v1/identity-bindings/evaluate", s.evaluateBindings)
	api("GET /api/v1/identity-bindings/{slug}", s.getBinding)
	api("PUT /api/v1/identity-bindings/{slug}", s.putBinding)
	api("PATCH /api/v1/identity-bindings/{slug}", s.patchBinding)
	api("DELETE /api/v1/identity-bindings/{slug}", s.deleteBinding)

	api("GET /api/v1/admin-tokens", s.listAdminTokens)
	api("POST /api/v1/admin-tokens", s.createAdminToken)
	api("GET /api/v1/admin-tokens/{slug}", s.getAdminToken)
	api("PATCH /api/v1/admin-tokens/{slug}", s.patchAdminToken)
	api("DELETE /api/v1/admin-tokens/{slug}", s.deleteAdminToken)
	api("GET /api/v1/admin-tokens/{slug}/assignments", s.tokenAssignments)
	api("PATCH /api/v1/admin-tokens/{slug}/assignments", s.tokenAssignments)
	api("POST /api/v1/admin-tokens/{slug}/rotate", s.rotateAdminToken)
	api("POST /api/v1/admin-tokens/{slug}/revoke", s.revokeAdminToken)

	api("POST /api/v1/revocations/jwts", s.revokeJWT)
	api("POST /api/v1/revocations/sessions", s.revokeSessions)

	api("GET /api/v1/upstreams/{slug}/audit-settings", s.localAuditSettings)
	api("PUT /api/v1/upstreams/{slug}/audit-settings", s.localAuditSettings)
	api("POST /api/v1/upstreams/{slug}/audit-settings/preview", s.localAuditSettings)
	api("GET /api/v1/virtual-servers/{slug}/audit-settings", s.localAuditSettings)
	api("PUT /api/v1/virtual-servers/{slug}/audit-settings", s.localAuditSettings)
	api("POST /api/v1/virtual-servers/{slug}/audit-settings/preview", s.localAuditSettings)
	api("GET /api/v1/upstreams/{slug}/invocation-security", s.upstreamInvocationSecurity)
	api("PUT /api/v1/upstreams/{slug}/invocation-security", s.upstreamInvocationSecurity)
	api("GET /api/v1/invocation-security/shared-services", s.sharedInvocationServices)
	api("PUT /api/v1/invocation-security/shared-services", s.sharedInvocationServices)
	api("GET /api/v1/invocation-security", s.invocationSecurity)
	api("PUT /api/v1/invocation-security", s.invocationSecurity)
	api("GET /api/v1/composite-options", s.newCompositeOptions)
	api("POST /api/v1/composite-upstreams", s.compositeUpstream)
	api("GET /api/v1/composite-upstreams/{slug}", s.compositeUpstream)
	api("PUT /api/v1/composite-upstreams/{slug}", s.compositeUpstream)
	api("GET /api/v1/plugins", s.listPlugins)
	api("GET /api/v1/plugins/{id}", s.getPlugin)
	api("GET /api/v1/plugins/{id}/changes", s.pluginChanges)
	api("POST /api/v1/plugins", s.uploadPlugin)
	api("DELETE /api/v1/plugins/{id}", s.deletePlugin)
	api("PUT /api/v1/plugins/{id}", s.updatePlugin)
	api("GET /api/v1/admission-settings", s.getAdmissionSettings)
	api("PUT /api/v1/admission-settings", s.putAdmissionSettings)
	api("GET /api/v1/audit-settings", s.getAuditSettings)
	api("PUT /api/v1/audit-settings", s.putAuditSettings)
	api("POST /api/v1/audit-preview", s.previewAuditPayload)
	api("GET /api/v1/audit-events/{event}/payload", s.getAuditPayload)
	api("GET /api/v1/audit-events", s.listAuditEvents)
	api("POST /api/v1/audit-events/{event}/legal-hold", s.placeLegalHold)
	api("GET /api/v1/audit-status", s.auditStatus)

	api("GET /api/v1/omni", s.omni)
	api("POST /api/v1/omni/reindex", s.omni)
	api("POST /api/v1/omni/preview", s.omni)
	api("GET /api/v1/export", s.exportConfig)
	api("POST /api/v1/apply", s.applyConfig)
	return mux
}

// principal is the authenticated caller.
type principal struct {
	Groups       []string       `json:"-"`
	Claims       map[string]any `json:"-"`
	ClaimsFresh  bool           `json:"claimsFresh,omitempty"`
	ClaimsExpire *time.Time     `json:"claimsExpire,omitempty"`
	TeamMember   bool           `json:"teamMember"`
	Name         string         `json:"name"`
	ID           string         `json:"id,omitempty"`
	Subject      string         `json:"subject,omitempty"`
	Issuer       string         `json:"issuer,omitempty"`
	Role         string         `json:"role"`
	// Via is "bootstrap-token", "admin-token" or "oidc".
	Via string `json:"via"`
}

// wrap adds authentication, role checks and problem+json error rendering.
func (s *Server) wrap(h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if permissionInspection(r.Pattern) || auditPolicyRoute(r) || authorizationManagementRoute(r) {
			w.Header().Set("Cache-Control", "no-store")
		}
		p, err := s.authorize(r)
		if err == nil && p == nil {
			err = apierror.Unauthorized()
		}
		if err == nil && s.Store == nil {
			err = apierror.New(503, "authorization_unavailable", "Authorization unavailable", "Authorization database unavailable")
		}
		if err == nil && authorizationManagementRoute(r) && p.Role != "admin" {
			err = apierror.Forbidden("platform admin required for authorization management")
		}
		configurationActive := false
		if err == nil {
			r, configurationActive, err = s.prepareConfiguration(r, p)
		}
		if err == nil && auditPolicyRoute(r) {
			r, err = s.preparePayloadPolicy(r)
		}

		if err != nil {
			s.recordDenial(r, p, err)
			apierror.Write(w, r, err, s.Log)
			return
		}
		if configurationActive {
			w.Header().Set("Cache-Control", "no-store")
		}
		accessRole := p.Role
		if configurationActive {
			accessRole = "admin"
		}
		r = r.WithContext(store.WithAccess(r.Context(), store.Access{Role: accessRole, Issuer: p.Issuer, Groups: p.Groups, Actor: p.ID, Write: r.Method != "GET" && r.Method != "HEAD"}))
		if r.Method != "GET" && r.Method != "HEAD" {
			a := store.ManagementActor{Type: p.Via, ID: p.ID, Name: p.Name, Issuer: p.Issuer, Subject: p.Subject}
			if p.Via == "admin-token" {
				a.Prefix = store.ManagementTokenPrefix(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			}
			r = r.WithContext(store.WithManagementActor(r.Context(), a, r.Pattern))
		}
		selected := h
		if (s.Store.ChangeManagement || r.Header.Get("X-VMCP-Change-Preview") != "" || r.Header.Get("X-VMCP-Apply-At") != "") && s.changeHandler(r.Pattern) != nil {
			selected = s.submitChange
		}
		if configurationActive && (r.Method == "GET" || r.Method == "HEAD" || permissionInspection(r.Pattern) || r.Pattern == metadataRequirementsRoute) {
			selected = func(w http.ResponseWriter, r *http.Request) error {
				return s.Store.ConfigurationRead(r.Context(), func(ctx context.Context) error { return h(w, r.WithContext(ctx)) })
			}
		}
		if err := s.audited(selected, w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)), p); err != nil {
			apierror.Write(w, r, err, s.Log)
		}
	})
}

type principalKey struct{}

// authorize identifies the caller, or returns nil when credentials are missing or invalid.
// The static bootstrap token is always a full admin; named tokens come from the database;
// browser sessions come from OIDC.
func (s *Server) authorize(r *http.Request) (*principal, error) {
	if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && tok != "" {
		// Hash first so the comparison time does not depend on the token length.
		a, b := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(s.AdminToken))
		if s.AdminToken != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1 {
			return &principal{Name: "bootstrap token", ID: "bootstrap", Role: oidc.RoleAdmin, Via: "bootstrap-token"}, nil
		}
		if !strings.HasPrefix(tok, "vmcpa_") {
			return nil, nil
		}
		scope, id, slug, ok, err := s.Store.LookupAdminIdentity(r.Context(), tok)
		if err != nil || !ok {
			return nil, err
		}
		role := oidc.RoleViewer
		if scope == store.ScopeAdmin {
			role = oidc.RoleAdmin
		}
		return &principal{Name: slug, ID: id, Role: role, Via: "admin-token"}, nil
	}
	if s.OIDC == nil {
		return nil, nil
	}
	sess, ok := s.OIDC.Session(r)
	if !ok {
		return nil, nil
	}
	member, err := s.Store.Reader().CheckTeamLogin(r.Context(), s.OIDC.Issuer(), sess.Groups)
	if err != nil {
		return nil, err
	}
	var claimsExpire *time.Time
	if !sess.ClaimsExpire.IsZero() {
		value := sess.ClaimsExpire
		claimsExpire = &value
	}
	p := &principal{Claims: sess.Claims, ClaimsFresh: sess.Claims != nil, ClaimsExpire: claimsExpire, Groups: sess.Groups, TeamMember: member, Name: sess.Name, ID: sess.Subject, Subject: sess.Subject, Issuer: s.OIDC.Issuer(), Role: sess.Role, Via: "oidc"}
	// Cookies are sent automatically by browsers; demand a header a cross-site form cannot set.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-VMCP-CSRF") == "" {
		return p, apierror.Forbidden("missing X-VMCP-CSRF header")
	}
	return p, nil
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) error {
	p := *r.Context().Value(principalKey{}).(*principal)
	w.Header().Set("Cache-Control", "no-store")
	return writeJSON(w, http.StatusOK, struct {
		principal
		ChangeManagement    bool `json:"changeManagement"`
		ManageChanges       bool `json:"manageChanges"`
		PermissionDiscovery bool `json:"permissionDiscovery"`
	}{p, s.Store.ChangeManagement, store.CanManageChanges(r.Context()), true})
}

func (s *Server) authConfig(w http.ResponseWriter, _ *http.Request) {
	_ = writeJSON(w, http.StatusOK, map[string]any{"oidc": s.OIDC != nil})
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
	return nil
}

// decode reads a strict JSON body: unknown fields and trailing data are rejected.
// Allow space for the JSON-escaped source and expanded operation schemas on save.
func requestBodyLimit(r *http.Request) int64 {
	switch r.Pattern {
	case "POST /api/v1/rest-imports":
		return 32 << 20
	case "POST /api/v1/upstreams", "PUT /api/v1/upstreams/{slug}", "PATCH /api/v1/upstreams/{slug}":
		return 16 << 20
	default:
		return maxBodyBytes
	}
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, requestBodyLimit(r)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return apierror.Validation([]apierror.FieldError{{Code: apierror.CodeValidationFailed, Message: "invalid JSON body: " + err.Error()}})
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return apierror.Validation([]apierror.FieldError{{Code: apierror.CodeValidationFailed, Message: "unexpected data after the JSON body"}})
	}
	return nil
}

func setETag(w http.ResponseWriter, version int64) {
	w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(version, 10)))
}

// parseIfMatch returns nil when the header is absent or "*".
func parseIfMatch(r *http.Request) (*int64, error) {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "" || h == "*" {
		return nil, nil
	}
	v, err := strconv.ParseInt(strings.Trim(h, `"`), 10, 64)
	if err != nil {
		return nil, apierror.PreconditionFailed()
	}
	return &v, nil
}

func (s *Server) setRevision(w http.ResponseWriter, r *http.Request) {
	if rev, err := store.Revision(r.Context(), s.Store.Pool); err == nil {
		if s.Log != nil {
			s.Log.InfoContext(r.Context(), "configuration revision observed", "route", r.Pattern, "revision", rev)
		}
		w.Header().Set("X-VMCP-Config-Revision", strconv.FormatInt(rev, 10))
	}
}

func pageParams(r *http.Request) (limit int, after string, enabled *bool, err error) {
	limit = defaultLimit
	q := r.URL.Query()
	var errs []apierror.FieldError
	if v := q.Get("limit"); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 1 || n > maxLimit {
			errs = append(errs, apierror.FieldError{Field: "limit", Code: apierror.CodeValidationFailed, Message: fmt.Sprintf("must be an integer between 1 and %d", maxLimit)})
		} else {
			limit = n
		}
	}
	if v := q.Get("cursor"); v != "" {
		b, perr := base64.RawURLEncoding.DecodeString(v)
		if perr != nil {
			errs = append(errs, apierror.FieldError{Field: "cursor", Code: apierror.CodeValidationFailed, Message: "invalid cursor"})
		}
		after = string(b)
	}
	if v := q.Get("enabled"); v != "" {
		b, perr := strconv.ParseBool(v)
		if perr != nil {
			errs = append(errs, apierror.FieldError{Field: "enabled", Code: apierror.CodeValidationFailed, Message: "must be true or false"})
		} else {
			enabled = &b
		}
	}
	if len(errs) > 0 {
		err = apierror.Validation(errs)
	}
	return limit, after, enabled, err
}

func cursorFor(slug string) *string {
	c := base64.RawURLEncoding.EncodeToString([]byte(slug))
	return &c
}

func queryBool(r *http.Request, name string, def bool) bool {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func (s *Server) getInfo(w http.ResponseWriter, r *http.Request) error {
	rev, err := store.Revision(r.Context(), s.Store.Pool)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"version": s.Version, "configRevision": rev, "tenantId": store.TenantID()})
}
