package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/bishoku/vmcp/core/internal/admission"
	"github.com/bishoku/vmcp/core/internal/agentauth"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/delivery"
	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

const (
	maxRequestBytes = 4 << 20
	callTimeout     = 60 * time.Second
)

// SnapshotProvider supplies inspection and freshness-checked authorization views.
type SnapshotProvider interface {
	Snapshot() *config.Snapshot
	AuthorizedSnapshot() (*config.Snapshot, error)
}

// Handler serves /mcp/v1/virtual/{slug}.
type Handler struct {
	composite          *singlePublication // C1 test fixture only.
	CompositeLookup    func(composite.Ticket) composite.Invoker
	OmniAllowAnonymous bool
	omniMu             sync.Mutex
	omniPublished      *omniPublishedCatalog
	Metrics            *telemetry.Registry
	ReserveInvocation  func(context.Context, string, string) error
	Snap               SnapshotProvider
	Sessions           *Manager
	Delivery           *delivery.Store
	Log                *slog.Logger

	// Audit receives one event per tool call and per denied request. Optional.
	Audit audit.Recorder

	// Limiter enforces calls per minute per agent key and per virtual server. Optional (nil = unlimited).
	Limiter ratelimit.Limiter

	// Breakers guards upstreams against repeated failures. Optional (nil disables).
	Breakers *resilience.Registry

	// TrustedProxies are the peers whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix

	// JWT verifies access tokens from an external identity provider. Optional (nil = agent keys only).
	JWT *agentauth.Verifier

	// OAuthScopes are advertised to clients and do not change authorization.
	OAuthScopes []string

	// PublicURL is the externally visible base URL, used in OAuth resource metadata. Optional.
	PublicURL     string
	activeStreams atomic.Int64
	workerWG      sync.WaitGroup
	workerMu      sync.Mutex
	workerStopped bool
	workerOnce    sync.Once
	workerCtx     context.Context
	workerCancel  context.CancelFunc
	budgetMu      sync.Mutex
	budgets       map[string]int
}

// Register mounts the virtual server routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /mcp/v1/virtual/{slug}", ingress(h.observeVirtual(h.post)))
	mux.HandleFunc("DELETE /mcp/v1/virtual/{slug}", ingress(h.observeVirtual(h.delete)))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp/v1/virtual/{slug}", h.resourceMetadata)
	// No server-initiated stream yet: tell clients so, as the spec allows.
	mux.HandleFunc("GET /mcp/v1/virtual/{slug}", ingress(h.observeVirtual(func(w http.ResponseWriter, r *http.Request) {
		if h.Delivery != nil {
			h.getStream(w, r)
			return
		}
		snap, fresh := h.requestSnapshot(w, r)
		if !fresh {
			return
		}
		vs, ok := snap.VirtualServers[r.PathValue("slug")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		owner, ok := h.authenticate(w, r, vs, snap)
		if !ok {
			return
		}
		sid := r.Header.Get("Mcp-Session-Id")
		if sid != "" {
			sess, err := h.Sessions.Resolve(r.Context(), sid)
			if err != nil {
				http.Error(w, "session store unavailable", 503)
				return
			}
			if sess == nil || sess.slug != vs.Slug || sess.owner != owner {
				http.Error(w, "unknown session", 404)
				return
			}
			if !validSessionVersion(w, r, sess) {
				return
			}
		}
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "server-initiated stream not supported", http.StatusMethodNotAllowed)
	})))
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	snap, fresh := h.requestSnapshot(w, r)
	if !fresh {
		return
	}
	initialRev := snap.Revision
	vs, ok := snap.VirtualServers[slug]
	if !ok {
		http.NotFound(w, r)
		return
	}
	owner, ok := h.authenticate(w, r, vs, snap)
	if !ok {
		return
	}
	authAt := time.Now()
	ctx := audit.WithTrace(withSubject(r.Context(), owner.Subject), r.Header.Get("traceparent"))

	release, admitted := h.acquire(owner, slug, h.ipString(r), snap.Admission)
	if !admitted {
		http.Error(w, "request concurrency limit exceeded", 429)
		return
	}
	slot := newAdmissionSlot(release)
	defer slot.releaseOnce()()
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		http.Error(w, "request body too large or unreadable", http.StatusRequestEntityTooLarge)
		return
	}
	_ = controller.SetReadDeadline(time.Time{})
	msg, err := mcp.Decode(body)
	if err != nil {
		var rpcErr *mcp.Error
		errors.As(err, &rpcErr)
		writeMessage(w, http.StatusBadRequest, &mcp.Message{JSONRPC: mcp.JSONRPCVersion, Error: rpcErr})
		return
	}

	// Reading a body may outlive the freshness window or a token's lifetime.
	snap, fresh = h.requestSnapshot(w, r)
	if !fresh {
		return
	}
	vs, ok = snap.VirtualServers[slug]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if snap.Revision != initialRev || time.Since(authAt) >= 25*time.Millisecond {
		currentOwner, ok := h.authenticate(w, r, vs, snap)
		if !ok {
			return
		}
		if currentOwner != owner {
			http.Error(w, "authorization changed; retry", http.StatusConflict)
			return
		}
	}
	ctx, dispatchSpan := h.Metrics.MCPRequest(ctx, msg.Method)
	defer dispatchSpan.End()
	switch msg.Method {
	case mcp.MethodToolsList, mcp.MethodDiscover, "resources/list", "resources/templates/list", "prompts/list", "resources/read", "resources/subscribe", "resources/unsubscribe", "prompts/get", "completion/complete":
		var virtual trace.Span
		ctx, virtual = otel.Tracer("vmcp/virtual").Start(ctx, "Virtual: "+vs.Slug, trace.WithAttributes(attribute.String("vmcp.virtual_server", vs.Slug), attribute.Int64("vmcp.config_revision", snap.Revision)))
		defer virtual.End()
	}
	r = r.WithContext(ctx)
	ctx, guard := h.dispatchContext(ctx, r, snap, vs, owner)
	if owner.Mode == discoveryOwnerMode && !discoveryMethodAllowed(msg) {
		h.record(ctx, audit.Event{RequestID: telemetry.RequestID(ctx), TraceID: audit.TraceFrom(ctx), Access: snap.ConsumerAudit(vs), Revision: snap.Revision, VirtualServer: slug, AgentKey: owner.Principal, ClientIP: h.ipString(r), Method: msg.Method, Status: "denied", Reason: "discovery key permits tool catalog access only"})
		http.Error(w, "discovery key permits tool catalog access only", http.StatusForbidden)
		return
	}
	if mcp.ModernRequest(r.Header, msg) {
		if invalid := mcp.ValidateModern(r.Header, msg); invalid != nil {
			writeMessage(w, 400, invalid)
			return
		}
		w = modernResultWriter{w, msg.Method}
		switch msg.Method {
		case mcp.MethodDiscover:
			caps := mcp.ServerCapabilities{Tools: &mcp.ToolsCapability{}}
			if owner.Mode != discoveryOwnerMode {
				// Legacy catalog flags also cover templates, subscriptions and completion.
				if vs.HasCatalogKind("resource") {
					caps.Resources = &mcp.ResourcesCapability{}
				}
				if vs.HasCatalogKind("prompt") {
					caps.Prompts = &mcp.ToolsCapability{}
				}
			}
			h.reply(w, msg.ID, mcp.DiscoverServer("vmcp:"+slug, vs.Instructions, caps))
		case mcp.MethodToolsList:
			h.listTools(w, msg, vs, snap.Revision)
		case "prompts/list":
			h.listCatalog(w, msg, vs, snap.Revision, "prompt", "prompts")
		case "resources/list", "resources/templates/list":
			if !vs.HasCatalogKind("resource") {
				writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "catalog capability unavailable"))
				return
			}
			if msg.Method == "resources/list" {
				h.listCatalog(w, msg, vs, snap.Revision, "resource", "resources")
				return
			}
			// Clients may query templates whenever resources are advertised.
			var params struct {
				Cursor string `json:"cursor"`
			}
			if json.Unmarshal(msg.Params, &params) != nil || params.Cursor != "" {
				writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid pagination"))
				return
			}
			h.reply(w, msg.ID, map[string]any{"resourceTemplates": []any{}})
		case mcp.MethodToolsCall, "resources/read", "prompts/get":
			sess, err := h.Sessions.newSession(slug, mcp.ProtocolVersion20260728)
			if err != nil {
				http.Error(w, "execution context unavailable", 503)
				return
			}
			defer sess.closeUpstreams()
			sess.owner = owner
			sess.keySlug = owner.Principal
			if msg.Method == mcp.MethodToolsCall {
				h.callTool(ctx, w, msg, vs, sess, snap, h.ipString(r), r.Header)
			} else {
				h.catalogCall(ctx, w, msg, vs, sess, snap, h.ipString(r))
			}
		default:
			writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "unsupported method"))
		}
		return
	}
	if msg.IsRequest() && msg.Method == mcp.MethodInitialize {
		if r.Header.Get("Mcp-Session-Id") != "" {
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidRequest, "initialize must start a new session"))
			return
		}
		h.initialize(r.Context(), w, msg, vs, owner)
		return
	}

	sid := r.Header.Get("Mcp-Session-Id")
	if sid == "" {
		http.Error(w, "missing Mcp-Session-Id header", http.StatusBadRequest)
		return
	}
	resolvedAt := time.Now()
	sess, err := h.Sessions.Resolve(r.Context(), sid)
	if err != nil {
		h.Log.ErrorContext(r.Context(), "session store unavailable", "err", err)
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if sess == nil || sess.slug != slug || sess.owner != owner {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	guard.sessionAt = resolvedAt
	// Preserve the existing initial JWT recheck window after session admission.
	// Absolute token expiry is checked independently on every dispatch.
	guard.credentialAt = time.Now()
	if err := checkAuthorization(ctx); err != nil {
		writeDenial(w, err)
		return
	}
	sess.touch()
	h.Sessions.Touch(r.Context(), sess)

	if !validSessionVersion(w, r, sess) {
		return
	}
	if msg.IsNotification() && msg.Method == mcp.MethodInitialized {
		if err := h.Sessions.Initialize(r.Context(), sess); err != nil {
			http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	ready, err := h.Sessions.Ready(r.Context(), sess)
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ready && msg.Method != mcp.MethodPing {
		if msg.IsRequest() {
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidRequest, "send notifications/initialized before normal operations"))
		} else {
			http.Error(w, "session not initialized", http.StatusBadRequest)
		}
		return
	}
	if h.Delivery != nil && h.deliveryInput(w, r, sess, msg, vs) {
		return
	}
	if !msg.IsRequest() {
		if msg.IsResponse() {
			http.Error(w, "no pending server request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}

	switch msg.Method {
	case "logging/setLevel":
		if h.Delivery == nil {
			writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "logging unavailable"))
			return
		}
		var p struct {
			Level string `json:"level"`
		}
		if json.Unmarshal(msg.Params, &p) != nil {
			writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid logging level"))
			return
		}
		if _, ok := logLevels[p.Level]; !ok {
			writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid logging level"))
			return
		}
		if h.auditDelivery(ctx, sess, "", "mcp.logging_set_level") != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if _, err := h.Delivery.Pool.Exec(ctx, `UPDATE sessions SET logging_level=$2 WHERE id=$1 AND terminated_at IS NULL`, sess.id, p.Level); err != nil {
			http.Error(w, "session unavailable", 503)
			return
		}
		sess.SetLoggingLevel(p.Level)
		h.reply(w, msg.ID, struct{}{})
	case mcp.MethodPing:
		h.reply(w, msg.ID, struct{}{})
	case mcp.MethodToolsList:
		h.listTools(w, msg, vs, snap.Revision)
	case "resources/list":
		h.listCatalog(w, msg, vs, snap.Revision, "resource", "resources")
	case "resources/templates/list":
		h.listCatalog(w, msg, vs, snap.Revision, "template", "resourceTemplates")
	case "prompts/list":
		h.listCatalog(w, msg, vs, snap.Revision, "prompt", "prompts")
	case "resources/read", "resources/subscribe", "resources/unsubscribe", "prompts/get", "completion/complete":
		if h.Delivery != nil {
			h.streamCall(ctx, w, r, msg, vs, sess, snap, slot)
			return
		}
		h.catalogCall(ctx, w, msg, vs, sess, snap, h.ipString(r))
	case mcp.MethodToolsCall:
		if h.Delivery != nil {
			h.streamCall(ctx, w, r, msg, vs, sess, snap, slot)
			return
		}
		h.callTool(ctx, w, msg, vs, sess, snap, h.ipString(r), r.Header)
	default:
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "method not found: "+msg.Method))
	}
}

const discoveryOwnerMode = "discovery-key"

func discoveryMethodAllowed(msg *mcp.Message) bool {
	switch msg.Method {
	case mcp.MethodDiscover, mcp.MethodInitialize, mcp.MethodToolsList, mcp.MethodPing:
		return msg.IsRequest()
	case mcp.MethodInitialized:
		return msg.IsNotification()
	}
	return false
}

func (h *Handler) initialize(ctx context.Context, w http.ResponseWriter, msg *mcp.Message, vs config.VirtualServer, owner Owner) {
	p, err := mcp.ValidateInitializeParams(msg.Params)
	if err != nil {
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid initialize params: "+err.Error()))
		return
	}

	version := mcp.NegotiateVersion(p.ProtocolVersion)
	sess, err := h.Sessions.Create(vs.Slug, version)
	if err != nil {
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "cannot create session"))
		return
	}
	sess.clientCapabilities = append(json.RawMessage(nil), p.Capabilities...)
	sess.keySlug = owner.Principal
	sess.owner = owner
	if err := h.Sessions.Persist(ctx, sess); err != nil {
		h.Sessions.Delete(sess.id)
		h.Log.ErrorContext(ctx, "cannot persist session", "err", err)
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "cannot create session"))
		return
	}
	w.Header().Set("Mcp-Session-Id", sess.id)
	caps := vs.CatalogCapabilities()
	if h.Delivery != nil {
		caps.Logging = &struct{}{}
	}
	caps.Tools = &mcp.ToolsCapability{ListChanged: h.Delivery != nil}
	if caps.Resources != nil {
		caps.Resources.ListChanged = h.Delivery != nil
		caps.Resources.Subscribe = caps.Resources.Subscribe && h.Delivery != nil
	}
	if caps.Prompts != nil {
		caps.Prompts.ListChanged = h.Delivery != nil
	}
	if owner.Mode == discoveryOwnerMode {
		caps = mcp.ServerCapabilities{Tools: &mcp.ToolsCapability{}}
	}
	h.reply(w, msg.ID, mcp.InitializeResult{
		Instructions:    vs.Instructions,
		ProtocolVersion: version,
		Capabilities:    caps,
		ServerInfo:      mcp.Implementation{Name: "vmcp:" + vs.Slug, Version: "0.1.0"},
	})
}

func (h *Handler) record(ctx context.Context, e audit.Event) {
	if e.RequestID == "" {
		e.RequestID = telemetry.RequestID(ctx)
	}
	if e.TraceID == "" {
		e.TraceID = audit.TraceFrom(ctx)
	}
	if rec, ok := h.Audit.(interface {
		RecordContext(context.Context, audit.Event)
	}); ok {
		rec.RecordContext(ctx, e)
		return
	}
	if h.Audit != nil {
		h.Audit.Record(e)
	}
}

func (h *Handler) ipString(r *http.Request) string {
	if ip, ok := h.clientIP(r); ok {
		return ip.String()
	}
	return ""
}

func (h *Handler) callTool(ctx context.Context, w http.ResponseWriter, msg *mcp.Message, vs config.VirtualServer, sess *Session, snap *config.Snapshot, ip string, incoming http.Header) {
	dispatch := trace.SpanFromContext(ctx)
	ctx, span := otel.Tracer("vmcp/virtual").Start(ctx, "Virtual tool")
	mode := "stateful"
	if sess.version == mcp.ProtocolVersion20260728 {
		mode = "stateless"
	}
	viaOmni, _ := ctx.Value(omniContextKey{}).(bool)
	if !viaOmni {
		dispatch.SetAttributes(attribute.String("vmcp.session.mode", mode), attribute.String("mcp.protocol.version", sess.version))
	}
	completion := telemetry.ToolCompletion{Server: vs.Slug}
	outcome := func(status, code string) {
		traceOutcome(span, status, code)
		if !viaOmni {
			traceOutcome(dispatch, status, code)
			completion.Outcome, completion.Reason = status, code
			completion.Complete(ctx)
		}
	}
	defer span.End()
	span.SetAttributes(attribute.String("vmcp.virtual_server", vs.Slug), attribute.Int64("vmcp.config_revision", snap.Revision))
	start := time.Now()
	ev := audit.Event{RequestID: telemetry.RequestID(ctx), Access: snap.ConsumerAudit(vs), Time: start, VirtualServer: vs.Slug, AgentKey: sess.keySlug, ClientIP: ip, Subject: subjectFrom(ctx), Method: msg.Method,
		ActorType: sess.owner.Mode, ActorID: sess.owner.CredentialID, Issuer: sess.owner.Issuer, Revision: snap.Revision, Action: "tools/call", Target: vs.Slug, TraceID: audit.TraceFrom(ctx)}
	if viaOmni {
		ev.Action = "omni/tools/call"
	}
	ev.Scope = "virtual"
	ev.LimitVirtual(snap.Audit.Local[vs.AuditDomain.ResourceID].Server)
	ev.Boundary = "virtual"
	ev.RawPayload = msg.Params
	var p mcp.CallToolParams
	paramsErr := json.Unmarshal(msg.Params, &p)
	ev.IDs = callerCorrelation(snap, sess.owner, p.Meta)
	if _, ok := h.Audit.(*audit.Runtime); ok {
		policy := snap.Audit
		ev.Policy = &policy
	}
	if parent, ok := ctx.Value(omniAuditParentKey{}).(audit.Event); ok {
		ev.IDs = parent.IDs
		ev.ParentOperationID = parent.OperationID
		ev.RequestID = parent.RequestID
		ev.Policy = parent.Policy
	}
	if requestID, ok := ctx.Value(deliveryRequestKey{}).(string); ok && ev.RequestID == "" {
		ev.RequestID = requestID
	}
	var responsePayload json.RawMessage
	finish := func(status, reason, code string) bool {
		ev.Status, ev.Reason, ev.DurationMS = status, reason, int(time.Since(start).Milliseconds())
		if status == "error" || status == "denied" {
			ev.RawPayload, _ = json.Marshal(map[string]string{"error": reason})
		}
		if len(responsePayload) > 0 {
			ev.RawPayload = responsePayload
		}
		if durable, ok := h.Audit.(audit.DurableRecorder); ok && ev.OperationID != "" {
			completion, cancel := context.WithTimeout(context.WithoutCancel(ctx), audit.WriteTimeout)
			defer cancel()
			if err := durable.Complete(completion, ev); err != nil {
				ev.Status = "error"
				outcome("error", "audit_completion")
				h.Log.ErrorContext(ctx, "audit outcome unavailable; operation incomplete", "err", err, "operation_id", ev.OperationID)
				return false
			}
		} else {
			h.record(ctx, ev)
		}
		outcome(status, code)
		return true
	}
	if paramsErr != nil || p.Name == "" {
		if !finish("error", "invalid params", "invalid_params") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid tools/call params"))
		return
	}
	if reason, blocked := vs.Blocked[p.Name]; blocked {
		// Membership in the configured block list bounds this alias.
		completion.Alias = p.Name
		traceAlias(span, vs.Slug, p.Name)
		done := h.Metrics.BeginOperation(telemetry.Operation{Family: "virtual_tool_calls", VirtualServer: vs.Slug, Tool: p.Name})
		defer func() { done(ev.Status) }()
		if !finish("denied", reason, "tool_blocked") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "tool not permitted: "+p.Name))
		return
	}
	vt, ok := vs.Lookup(p.Name)
	if !ok {
		if !finish("error", "unknown tool", "unknown_tool") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "unknown tool: "+p.Name))
		return
	}
	ev.Tool = vt.Tool.Name
	completion.Alias = vt.Tool.Name
	traceAlias(span, vs.Slug, vt.Tool.Name)
	done := h.Metrics.BeginOperation(telemetry.Operation{Family: "virtual_tool_calls", VirtualServer: vs.Slug, Tool: vt.Tool.Name})
	defer func() { done(ev.Status) }()
	if retry, limited := h.rateLimited(ctx, vs, snap, sess.keySlug); limited {
		secs := int(math.Ceil(retry.Seconds()))
		if !finish("denied", "rate limit", "rate_limit") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
		writeMessage(w, http.StatusTooManyRequests, mcp.NewErrorResponse(msg.ID, codeRateLimited, fmt.Sprintf("rate limit exceeded, retry in %ds", max(secs, 1))))
		return
	}
	up, ok := snap.Upstreams[vt.UpstreamID]
	if !ok {
		if !finish("error", "upstream unavailable", "upstream_unavailable") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		h.Log.ErrorContext(ctx, "tool references missing upstream", "tool", p.Name, "upstream_id", vt.UpstreamID)
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "upstream unavailable"))
		return
	}

	completion.Kind, completion.Upstream, completion.Operation = upstreamKind(up), up.Slug, vt.UpstreamName
	traceTarget(span, up, vt.UpstreamName)
	target, contextErr := prepareTarget(vs, up, p.Meta, incoming)
	if contextErr != nil {
		if !finish("error", contextErr.Error(), "target_context") {
			http.Error(w, "audit outcome unavailable", 503)
			return
		}
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, contextErr.Error()))
		return
	}
	ev.Upstream = up.Slug
	ev.LimitProvider(snap.Audit.Local[vt.UpstreamID].Tools[vt.UpstreamName])
	ctx, cancel := target.bind(ctx)
	defer cancel()

	invalidArguments := func(raw json.RawMessage) bool {
		if up.REST != nil {
			return false
		}
		if err := vs.ValidateArguments(vt.Tool, raw); err != nil {
			if !finish("denied", "invalid tool arguments", "invalid_arguments") {
				http.Error(w, "audit outcome unavailable", 503)
				return true
			}
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, err.Error()))
			return true
		}
		return false
	}
	if invalidArguments(p.Arguments) {
		return
	}
	args := p.Arguments
	if vs.PII != nil && vs.PII.MaskArguments {
		masked, n, err := vs.PII.MaskJSON(args)
		if err != nil {
			if !finish("error", "invalid arguments", "invalid_arguments") {
				http.Error(w, "audit outcome unavailable; operation may have completed", 503)
				return
			}
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "arguments are not valid JSON"))
			return
		}
		args, ev.Redactions = masked, n
		if invalidArguments(args) {
			return
		}
	}
	rule, decisionErr := h.decideInvocation(ctx, msg, snap, vs, sess.owner, up.ID, vt.UpstreamName, args, p.Meta, &target)
	if decisionErr != nil {
		writeDenial(w, decisionErr)
		outcome("denied", "invocation_policy")
		return
	}
	ctx = invocationGuard(ctx, msg, rule)
	ctx = context.WithValue(ctx, retryInvocationKey{}, rule.Retry)
	if len(rule.ApprovalServices) > 0 || (rule.Identity != nil && rule.Identity.Source == "caller_context") {
		ctx = context.WithValue(ctx, approvedInvocationKey{}, true)
	}
	if durable, ok := h.Audit.(audit.DurableRecorder); ok {
		var err error
		ev, err = durable.Admit(ctx, ev)
		if ev.RequestID != "" {
			w.Header().Set("X-Request-Id", ev.RequestID)
		}
		if err != nil {
			outcome("error", "audit_admission")
			http.Error(w, "audit admission unavailable", 503)
			return
		}
	}
	if runtime, ok := h.Audit.(*audit.Runtime); ok {
		ctx = audit.WithOperation(ctx, runtime, ev)
	}
	callStarted := time.Now()
	var result json.RawMessage
	var err error
	if up.Kind == "composite_rest" {
		if h.CompositeLookup != nil {
			result, err = h.callComposite(ctx, snap, vs, sess.owner, vt, args, p.Meta, incoming, &ev.Redactions)
		} else {
			result, err = h.callSingle(ctx, snap, vs, sess.owner, vt, args, p.Meta, incoming, &ev.Redactions)
		}
		if errors.Is(err, composite.ErrBusy) || errors.Is(err, composite.ErrUnavailable) {
			reason := "composite runtime unavailable"
			if errors.Is(err, errCompositeInterrupted) {
				reason = errCompositeInterrupted.Error()
			}
			if !finish("error", reason, "composite_error") {
				http.Error(w, "audit outcome unavailable", 503)
				return
			}
			writeMessage(w, 503, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, reason))
			return
		}
	} else {
		result, err = h.callResilient(ctx, sess, up, vt, args)
	}
	callDuration := time.Since(callStarted)
	if err != nil {
		if limited, ok := err.(*targetLimitError); ok {
			if !finish("denied", limited.Error(), "target_limit") {
				http.Error(w, "audit outcome unavailable", 503)
				return
			}
			if limited.retry > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(limited.retry.Seconds())))))
			}
			code := codeRateLimited
			if limited.status == http.StatusServiceUnavailable {
				code = mcp.CodeInternalError
			}
			writeMessage(w, limited.status, mcp.NewErrorResponse(msg.ID, code, limited.Error()))
			return
		}
		if errors.Is(err, errAuthorizationChanged) {
			_ = finish("denied", "authorization changed before dispatch", "authorization_changed")
			writeDenial(w, err)
			return
		}
		if errors.Is(err, errCircuitOpen) {
			if !finish("error", "circuit open", "circuit_open") {
				http.Error(w, "audit outcome unavailable; operation may have completed", 503)
				return
			}
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "upstream temporarily unavailable"))
			return
		}
		var rpcErr *mcp.Error
		if errors.As(err, &rpcErr) {
			// The upstream answered with a JSON-RPC error: relay it, minus any PII in its message.
			if vs.PII != nil {
				var n int
				masked := *rpcErr
				masked.Message, n = vs.PII.MaskString(rpcErr.Message)
				if len(masked.Data) > 0 {
					data, redactions, privacyErr := vs.PII.MaskJSON(masked.Data)
					n += redactions
					if privacyErr != nil {
						masked.Data = nil
						masked.Message = "upstream error data denied by privacy policy"
					} else {
						masked.Data = data
					}
				}
				rpcErr, ev.Redactions = &masked, ev.Redactions+n
			}
			responsePayload, _ = json.Marshal(map[string]any{"error": rpcErr})
			if !finish("error", "upstream rpc error", "upstream_rpc_error") {
				http.Error(w, "audit outcome unavailable; operation may have completed", 503)
				return
			}
			writeMessage(w, http.StatusOK, &mcp.Message{JSONRPC: mcp.JSONRPCVersion, ID: msg.ID, Error: rpcErr})
			return
		}
		if !finish("error", "upstream unavailable", "upstream_error") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
		reason, detail := netpolicy.Diagnostic(err)
		stage := "upstream_call"
		cause := err
		var restErr *restapi.ExecutionError
		if errors.As(err, &restErr) {
			stage = restErr.Stage
			if restErr.Unwrap() != nil {
				cause = restErr.Unwrap()
			}
			if stage == "tls_configuration" {
				reason, detail = "tls_configuration_invalid", "Check the upstream CA and client certificate configuration."
			}
		}
		h.Log.ErrorContext(ctx, "upstream call failed", "err", logdiag.Error(cause), "upstream", up.Slug, "tool", vt.UpstreamName,
			"category", "transport_failure", "reason", reason, "detail", detail, "stage", stage,
			"virtual_server", vs.Slug, "request_id", ev.RequestID, "trace_id", ev.TraceID,
			"duration_ms", callDuration.Milliseconds())
		writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "upstream unavailable"))
		return
	}
	// Composite execution already masked and validated both MCP representations.
	if up.Kind != "composite_rest" && vs.PII != nil {
		masked, n, err := vs.PII.MaskJSON(result)
		if err != nil {
			// Never forward a result we could not inspect.
			if !finish("error", "result could not be masked", "result_masking") {
				http.Error(w, "audit outcome unavailable; operation may have completed", 503)
				return
			}
			writeMessage(w, http.StatusOK, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "upstream result could not be processed"))
			return
		}
		result, ev.Redactions = masked, ev.Redactions+n
	}
	var res struct {
		IsError bool `json:"isError"`
	}
	_ = json.Unmarshal(result, &res)
	ev.RawPayload = result
	if res.IsError {
		if !finish("tool_error", "", "tool_error") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
	} else {
		if !finish("ok", "", "") {
			http.Error(w, "audit outcome unavailable; operation may have completed", 503)
			return
		}
	}
	writeMessage(w, http.StatusOK, &mcp.Message{JSONRPC: mcp.JSONRPCVersion, ID: msg.ID, Result: result})
}

// codeRateLimited is a JSON-RPC server error (the -32000..-32099 range is implementation defined).
const codeRateLimited = -32029

// rateLimited charges one call to the key's and the virtual server's budget. A limiter that
// cannot answer never blocks a call.
func (h *Handler) rateLimited(ctx context.Context, vs config.VirtualServer, snap *config.Snapshot, keySlug string) (time.Duration, bool) {
	if h.Limiter == nil {
		return 0, false
	}
	if lim := snap.KeyLimits[keySlug]; keySlug != "" && lim > 0 {
		if ok, retry, err := h.Limiter.Allow(ctx, "key:"+keySlug, lim); err == nil && !ok {
			return retry, true
		}
	}
	if vs.RateLimit > 0 {
		if ok, retry, err := h.Limiter.Allow(ctx, "vs:"+vs.Slug, vs.RateLimit); err == nil && !ok {
			return retry, true
		}
	}
	return 0, false
}

var errCircuitOpen = errors.New("circuit open")

// Breaker health is independent of tool success. A REST tool error has a nil
// Go error, while local authorization and audit failures must not trip the breaker.
func breakerOutcome(ctx context.Context, err error) resilience.Outcome {
	if errors.Is(err, errAuthorizationChanged) || errors.Is(err, audit.ErrUnavailable) {
		return resilience.Ignore
	}
	return resilience.Classify(ctx, err)
}

// callResilient retries only when the operator explicitly permits replay.
// Approval-bound calls and REST calls remain non-replayable.
func (h *Handler) callResilient(ctx context.Context, sess *Session, up config.Upstream, vt config.VirtualTool, args json.RawMessage) (json.RawMessage, error) {
	if up.REST != nil && up.Kind != "local" {
		identity := restIdentity(sess.owner, up.Tenant, sess.slug)
		var raw json.RawMessage
		err := h.runREST(ctx, up, vt.UpstreamName, args, identity, func(result restapi.OperationResult) error {
			var err error
			raw, err = result.MCP()
			return err
		})
		return raw, err
	}
	ctx = audit.WithProvider(ctx, up.Slug, up.AuditDomain)
	if up.Kind == "local" {
		if err := checkAuthorization(ctx); err != nil {
			return nil, err
		}
		text, err := up.Local.Render(vt.UpstreamName, args)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"content": []map[string]string{{"type": "text", "text": text}}})
	}
	return h.callMCP(ctx, sess, up, vt, args)
}

func (h *Handler) callMCP(ctx context.Context, sess *Session, up config.Upstream, vt config.VirtualTool, args json.RawMessage) (res json.RawMessage, err error) {
	ctx, span := startUpstream(ctx, up, vt.UpstreamName)
	var status string
	retries := 0
	defer func() {
		span.SetAttributes(attribute.Int("vmcp.retry.count", retries))
		endUpstream(span, status, err)
	}()
	br := h.Breakers.Get(up.ID)
	attempts := 1
	if approved, _ := ctx.Value(approvedInvocationKey{}).(bool); !approved && ctx.Value(retryInvocationKey{}) == "once" {
		attempts = 2
		// The outer loop owns the one permitted replay, including OAuth 401s.
	}
	for i := 0; i < attempts; i++ {
		if i > 0 {
			delay := 50*time.Millisecond + rand.N(200*time.Millisecond)
			span.AddEvent("retry scheduled", trace.WithAttributes(attribute.Int("vmcp.attempt", i+1), attribute.Int64("vmcp.retry.delay_ms", delay.Milliseconds())))
			select {
			case <-ctx.Done():
				return nil, err
			case <-time.After(delay):
			}
			// A replay must still see remote termination even within the
			// longer request-local session window.
			invalidateDispatch(ctx)
		}
		if err := checkAuthorization(ctx); err != nil {
			return nil, err
		}
		complete, allowed := br.Acquire()
		if !allowed {
			return nil, errCircuitOpen
		}
		retries = i
		done := h.Metrics.BeginOperation(telemetry.Operation{Family: "upstream_requests", Upstream: up.Slug, Method: mcp.MethodToolsCall, Tool: vt.UpstreamName})
		res, err = h.callUpstream(ctx, sess, up, vt.UpstreamName, args)
		status = operationOutcome(ctx, res, err)
		done(status)
		outcome := breakerOutcome(ctx, err)
		complete(outcome)
		if outcome != resilience.Failed {
			return res, err
		}

	}
	return res, err
}

// callUpstream dispatches once. Retire expired sessions before the caller considers replay.
func (h *Handler) callUpstream(ctx context.Context, sess *Session, up config.Upstream, tool string, args json.RawMessage) (json.RawMessage, error) {
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	c, release, err := sess.client(ctx, up)
	if err != nil {
		return nil, err
	}
	if err := checkAuthorization(ctx); err != nil {
		sess.reset(up.ID, c)
		release()
		return nil, err
	}
	h.notifyRoots(ctx, sess)
	if err := h.configureLogging(ctx, sess, c); err != nil {
		release()
		return nil, err
	}
	ctx = audit.WithUpstream(upstream.WithOrigin(ctx, up.Slug), up.Slug)
	res, err := c.CallTool(ctx, tool, args)
	release()
	if errors.Is(err, upstream.ErrSessionExpired) {
		sess.reset(up.ID, c)
	}
	return res, err
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	snap, fresh := h.requestSnapshot(w, r)
	if !fresh {
		return
	}
	vs, ok := snap.VirtualServers[r.PathValue("slug")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	owner, ok := h.authenticate(w, r, vs, snap)
	if !ok {
		return
	}
	sess, err := h.Sessions.Resolve(r.Context(), r.Header.Get("Mcp-Session-Id"))
	if err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	if sess == nil || sess.slug != r.PathValue("slug") || sess.owner != owner {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if !validSessionVersion(w, r, sess) {
		return
	}
	if err := h.Sessions.End(r.Context(), sess.id); err != nil {
		http.Error(w, "session store unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) reply(w http.ResponseWriter, id mcp.ID, result any) {
	m, err := mcp.NewResult(id, result)
	if err != nil {
		m = mcp.NewErrorResponse(id, mcp.CodeInternalError, "encode result")
	}
	writeMessage(w, http.StatusOK, m)
}

type modernResultWriter struct {
	http.ResponseWriter
	method string
}

func (w modernResultWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func writeMessage(w http.ResponseWriter, status int, m *mcp.Message) {
	if writer, modern := w.(modernResultWriter); modern {
		mcp.CompleteResult(writer.method, m)
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Second))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(m)
}

// A known session supplies the version when older clients omit the header.
func validSessionVersion(w http.ResponseWriter, r *http.Request, sess *Session) bool {
	version := r.Header.Get("MCP-Protocol-Version")
	if !mcp.SupportsVersion(sess.version) || (version != "" && version != sess.version) {
		http.Error(w, "unsupported or mismatched MCP-Protocol-Version", http.StatusBadRequest)
		return false
	}
	return true
}

// requestSnapshot never admits a request from an unconfirmed configuration.
func (h *Handler) requestSnapshot(w http.ResponseWriter, r *http.Request) (*config.Snapshot, bool) {
	snap, err := h.Snap.AuthorizedSnapshot()
	if err != nil || snap == nil {
		http.Error(w, "authorization configuration unavailable", 503)
		return nil, false
	}
	return snap, true
}

type authorizationGuardKey struct{}

var errAuthorizationChanged = errors.New("authorization changed before dispatch")

func checkAuthorization(ctx context.Context) error {
	if check, ok := ctx.Value(authorizationGuardKey{}).(func(context.Context) error); ok {
		return check(ctx)
	}
	return nil
}

// Admission counters are removed on release, so arbitrary identities cannot grow the map.
func (h *Handler) acquire(owner Owner, server, clientIP string, settings ...admission.Settings) (func(), bool) {
	principalKey := "principal:" + owner.Mode + ":" + owner.Principal + ":" + owner.Subject
	if owner.Mode == "anonymous" && clientIP != "" {
		principalKey = "principal:anonymous:" + clientIP
	}
	keys := []string{"all", "server:" + server, principalKey}
	cfg := admission.DefaultSettings()
	if len(settings) > 0 && settings[0] != (admission.Settings{}) {
		cfg = settings[0]
	}
	if cfg.Validate() != nil {
		return nil, false
	}
	return h.acquireBudgets(keys, []int{cfg.Total, cfg.PerServer, cfg.PerPrincipal})
}

func (h *Handler) acquireBudgets(keys []string, limits []int) (func(), bool) {
	h.budgetMu.Lock()
	defer h.budgetMu.Unlock()
	if h.budgets == nil {
		h.budgets = map[string]int{}
	}

	for i, key := range keys {
		if h.budgets[key] >= limits[i] {
			return nil, false
		}
	}
	for _, key := range keys {
		h.budgets[key]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			h.budgetMu.Lock()
			defer h.budgetMu.Unlock()
			for _, key := range keys {
				h.budgets[key]--
				if h.budgets[key] == 0 {
					delete(h.budgets, key)
				}
			}
		})
	}, true
}
