package virtual

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

func catalogRoute(vs config.VirtualServer, kind, exposed string, expand bool) (config.VirtualCatalogObject, string, bool) {
	return vs.CatalogRoute(kind, exposed, expand)
}

const listPageSize = 200

// Fixed-width cursors bind the offset to the revision and exact server/list.
func listCursor(v config.VirtualServer, kind string, rev int64, end int) string {
	digest := v.ListVersion(kind)
	b := binary.BigEndian.AppendUint64(digest[:], uint64(rev))
	return base64.RawURLEncoding.EncodeToString(binary.BigEndian.AppendUint64(b, uint64(end)))
}
func listOffset(cursor string, v config.VirtualServer, kind string, rev int64, size int) (int, bool) {
	if cursor == "" {
		return 0, true
	}
	if len(cursor) != 64 {
		return 0, false
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(b) != 48 {
		return 0, false
	}
	n := binary.BigEndian.Uint64(b[40:])
	digest := v.ListVersion(kind)
	return int(n), n > 0 && n < uint64(size) && n%listPageSize == 0 && binary.BigEndian.Uint64(b[32:]) == uint64(rev) && bytes.Equal(b[:32], digest[:])
}

func (h *Handler) listCatalog(w http.ResponseWriter, msg *mcp.Message, vs config.VirtualServer, revision int64, kind, field string) {
	if (kind == "prompt" && vs.CatalogCapabilities().Prompts == nil) || (kind != "prompt" && vs.CatalogCapabilities().Resources == nil) {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeMethodNotFound, "catalog capability unavailable"))
		return
	}
	var p struct {
		Cursor string `json:"cursor"`
	}
	if len(msg.Params) > 0 && json.Unmarshal(msg.Params, &p) != nil {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid pagination"))
		return
	}
	objects, err := vs.ListedCatalog(kind)
	if err != nil {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "catalog metadata cannot be inspected"))
		return
	}
	offset, ok := listOffset(p.Cursor, vs, kind, revision, len(objects))
	if !ok {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid or stale cursor"))
		return
	}
	end := min(offset+listPageSize, len(objects))
	result := map[string]any{field: objects[offset:end]}
	if end < len(objects) {
		result["nextCursor"] = listCursor(vs, kind, revision, end)
	}
	h.reply(w, msg.ID, result)
}
func (h *Handler) listTools(w http.ResponseWriter, msg *mcp.Message, vs config.VirtualServer, revision int64) {
	var p mcp.ListToolsParams
	if len(msg.Params) > 0 && json.Unmarshal(msg.Params, &p) != nil {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid pagination"))
		return
	}
	offset, ok := listOffset(p.Cursor, vs, "tool", revision, len(vs.Tools))
	if !ok {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInvalidParams, "invalid or stale cursor"))
		return
	}
	end := min(offset+listPageSize, len(vs.Tools))
	tools, err := vs.ListedTools(offset, end)
	if err != nil {
		writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, mcp.CodeInternalError, "tool metadata cannot be inspected"))
		return
	}
	res := mcp.ListToolsResult{Tools: tools}
	if end < len(vs.Tools) {
		res.NextCursor = listCursor(vs, "tool", revision, end)
	}
	h.reply(w, msg.ID, res)
}
func validatePromptArguments(o config.VirtualCatalogObject, p map[string]json.RawMessage) error {
	var args map[string]string
	if p["arguments"] != nil && (json.Unmarshal(p["arguments"], &args) != nil || args == nil) {
		return errors.New("prompt arguments must be strings")
	}
	var defs []struct {
		Name     string `json:"name"`
		Required bool   `json:"required"`
	}
	if raw := o.Definition["arguments"]; len(raw) > 0 && json.Unmarshal(raw, &defs) != nil {
		return errors.New("invalid prompt definition")
	}
	allowed := map[string]bool{}
	for _, d := range defs {
		allowed[d.Name] = true
		if _, ok := args[d.Name]; d.Required && !ok {
			return errors.New("required prompt argument is missing")
		}
	}
	for k, v := range args {
		if !allowed[k] || len(v) > 64<<10 {
			return errors.New("unknown or oversized prompt argument")
		}
	}
	return nil
}
func inspectCatalogResult(raw json.RawMessage, vs config.VirtualServer) (json.RawMessage, error) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, errors.New("invalid result")
	}
	var inspect func(any, int) error
	inspect = func(v any, depth int) error {
		if depth > 64 {
			return errors.New("content nesting exceeded")
		}
		switch x := v.(type) {
		case map[string]any:
			if vs.PII != nil {
				if _, ok := x["blob"]; ok {
					return errors.New("binary resource is not inspectable")
				}
				switch x["type"] {
				case "image", "audio":
					return errors.New("binary content is not inspectable")
				}
			}
			for _, child := range x {
				if err := inspect(child, depth+1); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range x {
				if err := inspect(child, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := inspect(value, 0); err != nil {
		return nil, err
	}
	if vs.PII != nil {
		masked, _, err := vs.PII.MaskJSON(raw)
		return masked, err
	}
	return raw, nil
}
func (h *Handler) catalogCall(ctx context.Context, w http.ResponseWriter, msg *mcp.Message, vs config.VirtualServer, sess *Session, snap *config.Snapshot, ip string) {
	fail := func(code int, message string) { writeMessage(w, 200, mcp.NewErrorResponse(msg.ID, code, message)) }
	var params map[string]json.RawMessage
	if json.Unmarshal(msg.Params, &params) != nil || params == nil {
		fail(mcp.CodeInvalidParams, "parameters must be an object")
		return
	}
	kind, selector := "resource", "uri"
	if msg.Method == "prompts/get" {
		kind, selector = "prompt", "name"
	}
	completion := msg.Method == "completion/complete"
	var ref map[string]json.RawMessage
	if completion {
		if json.Unmarshal(params["ref"], &ref) != nil {
			fail(mcp.CodeInvalidParams, "invalid completion reference")
			return
		}
		var typ string
		_ = json.Unmarshal(ref["type"], &typ)
		switch typ {
		case "ref/prompt":
			kind, selector = "prompt", "name"
		case "ref/resource":
			kind, selector = "template", "uri"
		default:
			fail(mcp.CodeInvalidParams, "unsupported completion reference")
			return
		}
	}
	var exposed string
	identity := params[selector]
	if completion {
		identity = ref[selector]
	}
	if json.Unmarshal(identity, &exposed) != nil || exposed == "" {
		fail(mcp.CodeInvalidParams, "missing catalog identity")
		return
	}
	modern := sess.version == mcp.ProtocolVersion20260728
	object, original, ok := catalogRoute(vs, kind, exposed, !completion && !modern)
	if !ok {
		code := -32002
		if modern {
			code = mcp.CodeInvalidParams
		}
		fail(code, "catalog object not found or not permitted")
		return
	}
	if msg.Method == "prompts/get" {
		if err := validatePromptArguments(object, params); err != nil {
			fail(mcp.CodeInvalidParams, err.Error())
			return
		}
	}
	up, ok := snap.Upstreams[object.UpstreamID]
	if !ok && object.Local == nil {
		fail(mcp.CodeInternalError, "upstream unavailable")
		return
	}
	if _, limited := h.rateLimited(ctx, vs, snap, sess.keySlug); limited {
		fail(codeRateLimited, "rate limit exceeded")
		return
	}
	if object.Local != nil && msg.Method != "resources/read" && msg.Method != "prompts/get" {
		fail(mcp.CodeMethodNotFound, "local capability operation unavailable")
		return
	}
	if completion && !object.Complete {
		fail(mcp.CodeMethodNotFound, "completion unavailable")
		return
	}
	if completion {
		var arg struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal(params["argument"], &arg) != nil || arg.Name == "" || len(arg.Value) > 64<<10 {
			fail(mcp.CodeInvalidParams, "invalid completion argument")
			return
		}
		ref[selector], _ = json.Marshal(original)
		params["ref"], _ = json.Marshal(ref)
	} else {
		params[selector], _ = json.Marshal(original)
	}
	if vs.PII != nil && vs.PII.MaskArguments {
		for _, key := range []string{"arguments", "argument", "context"} {
			if len(params[key]) > 0 {
				masked, _, err := vs.PII.MaskJSON(params[key])
				if err != nil {
					fail(mcp.CodeInvalidParams, "arguments cannot be inspected")
					return
				}
				params[key] = masked
			}
		}
	}
	raw, _ := json.Marshal(params)
	rule, decisionErr := h.decideInvocation(ctx, msg, snap, vs, sess.owner, object.UpstreamID, "", raw, params["_meta"], nil)
	if decisionErr != nil {
		writeDenial(w, decisionErr)
		return
	}
	ctx = invocationGuard(ctx, msg, rule)
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	ev := audit.Event{RequestID: telemetry.RequestID(ctx), Access: snap.ConsumerAudit(vs), Time: time.Now().UTC(), VirtualServer: vs.Slug, AgentKey: sess.keySlug, ClientIP: ip, Subject: subjectFrom(ctx), Method: msg.Method, ActorType: sess.owner.Mode, ActorID: sess.owner.CredentialID, Issuer: sess.owner.Issuer, Revision: snap.Revision, Action: msg.Method, Target: vs.Slug, Upstream: up.Slug, TraceID: audit.TraceFrom(ctx)}
	if id, ok := ctx.Value(deliveryRequestKey{}).(string); ok && ev.RequestID == "" {
		ev.RequestID = id
	}
	ev.Scope = "virtual"
	ev.LimitProvider(audit.Capture{})
	ev.LimitVirtual(snap.Audit.Local[vs.AuditDomain.ResourceID].Server)
	ev.Boundary = "virtual"
	ev.RawPayload = msg.Params
	if _, ok := h.Audit.(*audit.Runtime); ok {
		policy := snap.Audit
		ev.Policy = &policy
	}
	durable, strict := h.Audit.(audit.DurableRecorder)
	var err error
	if strict {
		ev, err = durable.Admit(ctx, ev)
		if err != nil {
			fail(mcp.CodeInternalError, "audit admission unavailable")
			return
		}
	}
	if runtime, ok := h.Audit.(*audit.Runtime); ok {
		ctx = audit.WithProvider(audit.WithOperation(ctx, runtime, ev), up.Slug, up.AuditDomain)
	}
	var result json.RawMessage
	if object.Local != nil {
		if err = checkAuthorization(ctx); err == nil {
			result, err = localCatalogResult(object, msg.Method, params)
		}
	} else if msg.Method == "resources/subscribe" || msg.Method == "resources/unsubscribe" {
		err = h.subscription(ctx, sess, object, exposed, original, snap.Revision, msg.Method == "resources/subscribe")
		result = json.RawMessage(`{}`)
	} else {
		result, err = h.callCatalogUpstream(ctx, sess, up, msg.Method, raw)
	}
	if err == nil {
		result, err = inspectCatalogResult(result, vs)
	}
	if err == nil && msg.Method == "resources/read" {
		var body map[string]json.RawMessage
		var contents []map[string]json.RawMessage
		if json.Unmarshal(result, &body) != nil || json.Unmarshal(body["contents"], &contents) != nil || contents == nil {
			err = errors.New("invalid resource response")
		} else {
			for _, c := range contents {
				var uri string
				_ = json.Unmarshal(c["uri"], &uri)
				if uri != original {
					err = errors.New("unselected resource in response")
					break
				}
				c["uri"], _ = json.Marshal(exposed)
			}
			body["contents"], _ = json.Marshal(contents)
			result, _ = json.Marshal(body)
		}
	}
	ev.RawPayload = result
	ev.Status = "ok"
	if err != nil {
		ev.Status = "error"
		ev.Reason = "catalog operation failed"
		ev.RawPayload = json.RawMessage(`{"error":"catalog operation failed"}`)
	}
	if strict {
		finishCtx, done := context.WithTimeout(context.WithoutCancel(ctx), audit.WriteTimeout)
		finishErr := durable.Complete(finishCtx, ev)
		done()
		if finishErr != nil {
			fail(mcp.CodeInternalError, "audit outcome unavailable")
			return
		}
	} else {
		h.record(ctx, ev)
	}
	if errors.Is(err, errAuthorizationChanged) {
		writeDenial(w, err)
		return
	}
	if err != nil {
		fail(mcp.CodeInternalError, "catalog operation failed or content cannot be inspected")
		return
	}
	writeMessage(w, 200, &mcp.Message{JSONRPC: mcp.JSONRPCVersion, ID: msg.ID, Result: result})
}
func (h *Handler) callCatalogUpstream(ctx context.Context, sess *Session, up config.Upstream, method string, params json.RawMessage) (result json.RawMessage, callErr error) {
	ctx, span := startUpstream(ctx, up, mcp.TelemetryMethod(method))
	done := h.Metrics.BeginOperation(telemetry.Operation{Family: "upstream_requests", Upstream: up.Slug, Method: method})
	defer func() {
		status := operationOutcome(ctx, result, callErr)
		done(status)
		endUpstream(span, status, callErr)
	}()
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	c, release, err := sess.client(ctx, up)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	if sess.version != mcp.ProtocolVersion20260728 {
		h.notifyRoots(ctx, sess)
		if err := h.configureLogging(ctx, sess, c); err != nil {
			return nil, err
		}
	}
	ctx = upstream.WithOrigin(ctx, up.Slug)
	return upstream.Call(ctx, c, method, params)
}
