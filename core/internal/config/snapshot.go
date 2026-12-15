package config

import (
	"crypto/sha256"
	"encoding/json"
	"github.com/bishoku/vmcp/core/internal/admission"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/correlation"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"net/netip"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/localtools"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/oauthtoken"
	"github.com/bishoku/vmcp/core/internal/pii"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/tlsconf"
)

// Snapshot is the immutable, versioned configuration the data plane serves from.
// The control plane produces it; the data plane swaps it in atomically.
type Snapshot struct {
	catalogBases       map[string]VirtualServer
	RESTOwners         map[string]string
	Publications       composite.Catalog
	CompositeSources   map[string]composite.Source
	Admission          admission.Settings
	InvocationSecurity invocation.Settings
	invocationPlans    *invocation.Plans
	AuditTenant        string
	Audit              audit.Settings
	Revision           int64
	Upstreams          map[string]Upstream      // keyed by upstream ID
	VirtualServers     map[string]VirtualServer // keyed by slug (single tenant for now)
	AgentKeys          map[string]AgentKey      // keyed by string(SHA-256 of the key)
	KeyLimits          map[string]int           // principal (agent key slug or "oauth:<binding>") -> calls per minute
	Bindings           []Binding                // identity bindings of enabled bindings, ordered by slug
}

// PrepareInvocationPlans runs before publication. Never carry compiled
// policies across snapshots, even if REST schemas can be reused.
func (s *Snapshot) PrepareInvocationPlans() error {
	plans, err := s.InvocationSecurity.CompilePlans()
	s.invocationPlans = plans
	return err
}

func (s *Snapshot) InvocationPlan(upstream, tool string) (invocation.Plan, error) {
	if s.invocationPlans == nil {
		return s.InvocationSecurity.Plan(upstream, tool)
	}
	return s.invocationPlans.Lookup(upstream, tool), nil
}

// AgentKey authorizes an agent to use some virtual servers. Revoked keys are not loaded.
type AgentKey struct {
	DiscoveryOnly    bool
	AuditCorrelation correlation.Config
	ID               string
	Slug             string
	Allowed          []netip.Prefix // empty = any address
	ExpiresAt        *time.Time
	Servers          map[string]bool // virtual server slugs
	// RateLimit is calls per minute; 0 = unlimited.
	RateLimit int
}

// Condition is one claim test of an identity binding; all conditions of a binding must hold.
type Condition struct {
	Claim string `json:"claim"`
	Op    string `json:"op"`
	Value string `json:"value,omitempty"`
}

// Binding authorizes holders of an IdP token whose claims match to use some virtual servers.
type Binding struct {
	AuditCorrelation correlation.Config
	ID               string
	Slug             string
	Conditions       []Condition
	Allowed          []netip.Prefix // empty = any address
	Servers          map[string]bool
	RateLimit        int // calls per minute; 0 = unlimited
}

// Principal is the name used in audit, sessions and rate limits for a token holder.
func (b Binding) Principal() string { return "oauth:" + b.Slug }

// Upstream is a physical MCP server. Headers are already decrypted.
type Upstream struct {
	AuditDomain           audit.AccessDomain
	RequestHeaderMappings []callercontext.HeaderMapping `json:"requestHeaderMappings,omitempty"`
	CallerContext         *callercontext.Config
	Kind                  string
	Tenant                string
	REST                  *restapi.Compiled
	RESTQuota             restapi.Quota `json:"-"`
	Local                 *localtools.Compiled
	// RESTSourceHash identifies decrypted source bytes for immutable schema reuse.
	RESTSourceHash [32]byte `json:"-"`
	Instructions   string
	ID             string
	Slug           string
	URL            string
	// FallbackURLs are tried in order when URL does not answer.
	FallbackURLs []string
	Headers      map[string]string
	// Transport is "streamable_http" or "sse".
	Transport string
	// TLS carries the custom CA / SNI / mTLS settings (zero = system defaults).
	TLS tlsconf.Settings
	// OAuth, when set, makes the gateway fetch client_credentials tokens for this upstream (secret decrypted).
	OAuth          *oauthtoken.Config
	fingerprint    [32]byte
	hasFingerprint bool
}

// WithPrecomputedFingerprint returns a copy of u with its connection fingerprint precalculated.
func (u Upstream) WithPrecomputedFingerprint() Upstream {
	u.hasFingerprint = false
	u.fingerprint = [32]byte{}
	u.fingerprint = u.Fingerprint()
	u.hasFingerprint = true
	return u
}

// VirtualServer is an agent-facing endpoint exposing a filtered set of upstream tools.
type VirtualServer struct {
	UpstreamMetadata callercontext.Metadata `json:"-"`
	AuditDomain      audit.AccessDomain
	OmniEnabled      bool
	Description      string
	Project          string
	Guidance         Guidance
	Instructions     string
	Slug             string
	Name             string
	ClientFeatures   ClientFeatures
	AuthRequired     bool
	// RateLimit is calls per minute across all callers; 0 = unlimited.
	RateLimit int
	// PII is nil when masking is off.
	PII     *pii.Masker
	Tools   []VirtualTool
	Catalog []VirtualCatalogObject
	// Blocked maps exposed names of tools hidden by policy to the reason.
	Blocked   map[string]string
	toolIndex map[string]int
	prepared  *preparedCatalog
}

// WithToolIndex returns a copy of v with an O(1) tool lookup index built from Tools.
func (v VirtualServer) WithToolIndex() VirtualServer {
	if len(v.Tools) == 0 {
		v.toolIndex = nil
		return v
	}
	idx := make(map[string]int, len(v.Tools))
	for i, t := range v.Tools {
		idx[t.Tool.Name] = i
	}
	v.toolIndex = idx
	return v
}

// VirtualTool maps an exposed tool to its upstream origin.
// Tool.Name is the exposed (namespaced or aliased) name; UpstreamName is the original.
type VirtualTool struct {
	UpstreamID   string
	UpstreamName string
	Tool         mcp.Tool
}

// Lookup finds a tool by its exposed name.
func (v VirtualServer) Lookup(exposed string) (VirtualTool, bool) {
	if v.toolIndex != nil {
		if i, ok := v.toolIndex[exposed]; ok && i >= 0 && i < len(v.Tools) && v.Tools[i].Tool.Name == exposed {
			return v.Tools[i], true
		}
		return VirtualTool{}, false
	}
	for _, t := range v.Tools {
		if t.Tool.Name == exposed {
			return t, true
		}
	}
	return VirtualTool{}, false
}

// ExposedName returns the alias when set, otherwise "{upstreamSlug}__{tool}".
func ExposedName(upstreamSlug, tool, alias string) string {
	if alias != "" {
		return alias
	}
	return upstreamSlug + "__" + tool
}

// Fingerprint identifies every setting used to establish an upstream connection.
// Canonical JSON sorts header map keys. The digest must never be logged (it covers secrets).
func (u Upstream) Fingerprint() [32]byte {
	if u.hasFingerprint {
		return u.fingerprint
	}
	b, _ := json.Marshal(u)
	return sha256.Sum256(b)
}
