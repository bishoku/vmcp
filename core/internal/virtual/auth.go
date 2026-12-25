package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/agentauth"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/telemetry"
)

// Owner binds a session to an authentication mode and immutable credential identity.
// Principal remains the human-readable audit/rate-limit label.
type Owner struct {
	Mode         string
	Principal    string
	CredentialID string
	Issuer       string
	Subject      string
}

type subjectKey struct{}

// withSubject carries the JWT subject of the caller to the audit event of a tool call.
func withSubject(ctx context.Context, subject string) context.Context {
	if subject == "" {
		return ctx
	}
	return context.WithValue(ctx, subjectKey{}, subject)
}

func subjectFrom(ctx context.Context) string {
	s, _ := ctx.Value(subjectKey{}).(string)
	return s
}

// authenticate checks the credentials of a request to vs: an agent key, or, when JWT auth is
// configured, an access token from the identity provider mapped through identity bindings. It
// returns the verified owner, or writes the failure response and returns ok=false.
// It runs on every request against a freshness-checked snapshot; expiry is checked locally.
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request, vs config.VirtualServer, snap *config.Snapshot) (Owner, bool) {
	owner, denied := h.verifyCaller(r, vs, snap)
	return respondOwner(w, owner, denied)
}

func (h *Handler) verifyCaller(r *http.Request, vs config.VirtualServer, snap *config.Snapshot) (Owner, *denial) {
	if !vs.AuthRequired && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+store.DiscoveryKeyPrefix) {
		return Owner{Mode: "anonymous"}, nil
	}
	return h.verifyCredential(r, vs, snap, true, true)
}

// authenticateRuntime validates credentials and IP restrictions even for public Omni targets.
func (h *Handler) authenticateRuntime(w http.ResponseWriter, r *http.Request, vs config.VirtualServer, snap *config.Snapshot, requireAssignment bool) (Owner, bool) {
	owner, denied := h.verifyCredential(r, vs, snap, requireAssignment, false)
	return respondOwner(w, owner, denied)
}

func (h *Handler) credentialDenial(r *http.Request, vs config.VirtualServer, snap *config.Snapshot, status int, msg, subject string, invalidToken bool, extra ...any) *denial {
	action := ""
	switch hint := r.Header.Get("Mcp-Method"); hint {
	case "initialize", "ping", "server/discover", "tools/list", "tools/call", "resources/list", "resources/read", "prompts/list", "prompts/get":
		action = "client-reported " + hint
	}
	if h.Log != nil && (h.Audit != nil || len(extra) > 0) {
		h.Log.InfoContext(r.Context(), "virtual server access denied", append([]any{"virtual_server", vs.Slug, "status", status, "reason", msg, "reported_action", action}, extra...)...)
	}
	h.record(r.Context(), audit.Event{RequestID: telemetry.RequestID(r.Context()), TraceID: audit.TraceID(r.Header.Get("traceparent")), Action: action, Access: snap.ConsumerAudit(vs), Revision: snap.Revision, VirtualServer: vs.Slug, ClientIP: h.ipString(r), Method: r.Method, Subject: subject, Status: "denied", Reason: msg})
	d := rejectDispatch(status, msg)
	if status == http.StatusUnauthorized {
		ch := `Bearer realm="vmcp"`
		if h.JWT != nil {
			ch += `, resource_metadata="` + h.publicBase(r) + "/.well-known/oauth-protected-resource/mcp/v1/virtual/" + vs.Slug + `"`
			if len(h.OAuthScopes) > 0 {
				ch += `, scope="` + strings.Join(h.OAuthScopes, " ") + `"`
			}
			if invalidToken {
				ch += `, error="invalid_token"`
			}
		}
		d.challenge = ch
	}
	return d
}

func (h *Handler) verifyCredential(r *http.Request, vs config.VirtualServer, snap *config.Snapshot, requireAssignment, allowDiscovery bool) (Owner, *denial) {
	deny := func(status int, msg, subject string, invalidToken bool) (Owner, *denial) {
		return Owner{}, h.credentialDenial(r, vs, snap, status, msg, subject, invalidToken)
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return deny(http.StatusUnauthorized, "agent key or access token required", "", false)
	}
	if h.JWT != nil && agentauth.LooksLikeJWT(tok) {
		started := time.Now()
		id, err := h.JWT.Verify(r.Context(), tok)
		if err != nil {
			stage, cause := "jwt_verification", err
			var failure *agentauth.VerificationError
			if errors.As(err, &failure) {
				stage, cause = failure.Stage, failure.Cause
			}
			fields := []any{"stage", stage, "error", logdiag.Error(cause), "duration_ms", time.Since(started).Milliseconds()}
			if stage == "jwks_fetch" || stage == "revocation_check" {
				if h.Log != nil {
					h.Log.WarnContext(r.Context(), "access token verification dependency failed", append(fields, "virtual_server", vs.Slug)...)
				}
				return deny(http.StatusUnauthorized, "invalid access token", "", true)
			}
			return Owner{}, h.credentialDenial(r, vs, snap, http.StatusUnauthorized, "invalid access token", "", true, fields...)
		}
		ip, ipKnown := h.clientIP(r)
		bindings := snap.Bindings
		if !requireAssignment {
			bindings = append([]config.Binding(nil), bindings...)
			for n := range bindings {
				bindings[n].Servers = map[string]bool{vs.Slug: true}
			}
		}
		b, outcome := agentauth.Resolve(bindings, id.Claims, vs.Slug, func(b config.Binding) bool {
			return len(b.Allowed) == 0 || (ipKnown && anyContains(b.Allowed, ip))
		})
		switch outcome {
		case agentauth.Allowed:
			ctx := context.WithValue(r.Context(), tokenExpiryKey{}, id.Expiry)
			*r = *r.WithContext(context.WithValue(ctx, assuranceKey{}, invocation.ClaimsIdentity("oauth", b.ID, h.JWT.Issuer(), id.Subject, id.Claims)))
			return Owner{Mode: "oauth", Principal: b.Principal(), CredentialID: b.ID, Issuer: h.JWT.Issuer(), Subject: id.Subject}, nil
		case agentauth.NoMatch:
			return deny(http.StatusForbidden, "no identity binding matches this token", id.Subject, false)
		case agentauth.ServerDenied:
			return deny(http.StatusForbidden, "token is not allowed on this virtual server", id.Subject, false)
		}
		return deny(http.StatusForbidden, "client address not allowed", id.Subject, false)
	}
	key, ok := snap.AgentKeys[string(store.AgentKeyDigest(tok))]
	if !ok || (key.ExpiresAt != nil && !key.ExpiresAt.After(time.Now())) {
		return deny(http.StatusUnauthorized, "invalid agent key", "", false)
	}
	if requireAssignment && !key.Servers[vs.Slug] {
		return deny(http.StatusForbidden, "agent key is not allowed on this virtual server", "", false)
	}
	if len(key.Allowed) > 0 {
		ip, ok := h.clientIP(r)
		if !ok || !anyContains(key.Allowed, ip) {
			return deny(http.StatusForbidden, "client address not allowed", "", false)
		}
	}
	mode := "agent-key"
	if key.DiscoveryOnly {
		if !allowDiscovery || r.Method == http.MethodGet {
			return deny(http.StatusForbidden, "discovery key permits tool catalog access only", "", false)
		}
		mode = discoveryOwnerMode
	}
	return Owner{Mode: mode, Principal: key.Slug, CredentialID: key.ID}, nil
}

// publicBase is the externally visible base URL of the data plane, for resource metadata.
func (h *Handler) publicBase(r *http.Request) string {
	if h.PublicURL != "" {
		return strings.TrimRight(h.PublicURL, "/")
	}
	scheme, host := "http", r.Host
	if r.TLS != nil {
		scheme = "https"
	}
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && anyContains(h.TrustedProxies, peer.Addr().Unmap()) {
		if v := r.Header.Get("X-Forwarded-Proto"); v == "http" || v == "https" {
			scheme = v
		}
		if v := r.Header.Get("X-Forwarded-Host"); v != "" {
			host = v
		}
	}
	return scheme + "://" + host
}

func anyContains(ps []netip.Prefix, ip netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// clientIP returns the caller's address. X-Forwarded-For is honoured only when the
// direct peer is a trusted proxy; it is read right to left, stopping at the first
// address that is not itself a trusted proxy.
func (h *Handler) clientIP(r *http.Request) (netip.Addr, bool) {
	if ip, ok := r.Context().Value(verifiedOmniIPKey{}).(netip.Addr); ok {
		return ip, ip.IsValid()
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	peer = peer.Unmap()
	if !anyContains(h.TrustedProxies, peer) {
		return peer, true
	}
	parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return netip.Addr{}, false
		}
		a = a.Unmap()
		if !anyContains(h.TrustedProxies, a) {
			return a, true
		}
		peer = a
	}
	return peer, true
}

// resourceMetadata serves RFC 9728 protected-resource metadata so MCP clients can find the
// authorization server of a virtual server that accepts access tokens.
func (h *Handler) resourceMetadata(w http.ResponseWriter, r *http.Request) {
	vs, ok := h.Snap.Snapshot().VirtualServers[r.PathValue("slug")]
	if h.JWT == nil || !ok || !vs.AuthRequired {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	metadata := map[string]any{
		"resource":                 h.publicBase(r) + "/mcp/v1/virtual/" + vs.Slug,
		"authorization_servers":    []string{h.JWT.Issuer()},
		"bearer_methods_supported": []string{"header"},
	}
	if len(h.OAuthScopes) > 0 {
		metadata["scopes_supported"] = h.OAuthScopes
	}
	_ = json.NewEncoder(w).Encode(metadata)
}
