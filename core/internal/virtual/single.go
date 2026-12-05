package virtual

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/toolschema"
)

// C1 pins one edge to an immutable snapshot. Only tests install a publication.
// The guest can select a logical name and arguments, never a destination.
// Splitting the guest at the call makes a second dispatch or swallowed denial impossible.
type singleBinding struct {
	server, parent, tool, digest    string
	revision                        int64
	dependency, upstream, operation string
	contract                        restapi.DependencyContract
}
type singlePublication struct {
	snapshot   *config.Snapshot
	binding    singleBinding
	prepared   singleBinding
	dependency *restapi.PreparedDependency
	output     *toolschema.Compiled
	schema     json.RawMessage

	limits  invocationLimits
	request func(context.Context, json.RawMessage) (string, json.RawMessage, error)
	result  func(context.Context, json.RawMessage) (json.RawMessage, error)
}

// prepare validates the pinned binding before publication. A caller cannot redirect it.
func (p *singlePublication) prepare(snap *config.Snapshot, exposed string) error {
	p.snapshot = nil
	invalid := errors.New("invalid composite publication")
	b := p.binding
	if snap == nil || !p.limits.valid() {
		return invalid
	}
	vs, ok := snap.VirtualServers[b.server]
	if !ok {
		return invalid
	}
	vt, ok := vs.Lookup(exposed)
	if !ok || vt.UpstreamID != b.parent || vt.UpstreamName != b.tool {
		return invalid
	}
	up, ok := p.resolve(snap, vs, vt)
	if !ok {
		return invalid
	}
	dep, err := up.REST.PrepareDependency(b.operation)
	if err != nil || dep.Contract != b.contract {
		return invalid
	}
	output := toolschema.Compile(vt.Tool.OutputSchema)
	if err := output.Err(); err != nil {
		return invalid
	}
	p.prepared = b
	p.dependency = dep
	p.schema = bytes.Clone(vt.Tool.OutputSchema)
	p.output = output
	p.snapshot = snap
	return nil
}

func (p *singlePublication) resolve(snap *config.Snapshot, vs config.VirtualServer, vt config.VirtualTool) (config.Upstream, bool) {
	b := p.binding
	parent := snap.Upstreams[b.parent]
	source, exists := snap.CompositeSources[b.parent]
	if !exists || parent.ID != b.parent || parent.Kind != "composite_rest" || source.Digest != b.digest || source.Revision != b.revision {
		return config.Upstream{}, false
	}
	if b.server != vs.Slug || b.parent != vt.UpstreamID || b.tool != vt.UpstreamName ||
		b.digest == "" || b.revision <= 0 || b.dependency == "" || b.upstream == "" || b.operation == "" {
		return config.Upstream{}, false
	}
	target, found := snap.CompositeTargets[b.upstream]
	up, ok := snap.Upstreams[b.upstream]
	if !ok || up.ID != b.upstream || up.Kind != "rest" || up.REST == nil || !found || !target.Quota.Valid() || !composite.InScope(parent.Tenant, source.OwnerTeam, up.Tenant, target.OwnerTeam) {
		return config.Upstream{}, false
	}
	op := up.REST.Operations[b.operation]
	plan, err := snap.InvocationPlan(up.ID, b.operation)
	if err != nil || !composite.Allowed(op, plan) {
		return config.Upstream{}, false
	}
	return up, true
}

func (h *Handler) callSingle(ctx context.Context, snap *config.Snapshot, vs config.VirtualServer, owner Owner, vt config.VirtualTool, args, meta json.RawMessage, incoming http.Header, redactions *int) (json.RawMessage, error) {
	denied := rejectDispatch(http.StatusForbidden, "dependency unavailable")
	p := h.composite
	if p == nil || p.snapshot != snap || p.prepared != p.binding || p.dependency == nil || p.dependency.Contract != p.binding.contract || !bytes.Equal(p.schema, vt.Tool.OutputSchema) || p.request == nil || p.result == nil {
		return nil, denied
	}
	up, ok := p.resolve(snap, vs, vt)
	if !ok {
		return nil, denied
	}
	b := p.binding
	ctx, cancel := context.WithTimeout(ctx, p.limits.Timeout)
	defer cancel()
	budget := messageBudget(p.limits.Bytes)
	if err := budget.take(ctx, len(args)); err != nil {
		return nil, err
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	name, input, err := p.request(ctx, args)
	if limitErr := budget.take(ctx, len(name)+len(input)); limitErr != nil {
		return nil, limitErr
	}
	if err != nil || name != b.dependency || !json.Valid(input) {
		return nil, denied
	}
	if vs.PII != nil && vs.PII.MaskArguments {
		if !up.REST.Operations[b.operation].ValidArguments(input) {
			return nil, denied
		}
		input, _, err = vs.PII.MaskJSON(input)
		if err != nil {
			return nil, denied
		}
	}
	if len(input) > maxGuestMessage {
		return nil, denied
	}
	target, err := prepareTarget(up, meta, incoming)
	if err != nil {
		return nil, denied
	}
	// Replace target headers and meta while retaining the parent guard and deadline.
	ctx, stop := target.bind(ctx)
	defer stop()
	projected, err := h.dependencyStep(ctx, vs, owner, up, p.binding.operation, p.dependency, p.snapshot.CompositeTargets[up.ID].Quota, input, budget.take)
	if err != nil {
		return nil, err
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	output, err := p.result(ctx, projected)
	if limitErr := budget.take(ctx, len(output)); limitErr != nil {
		return nil, limitErr
	}
	if err != nil || !json.Valid(output) {
		return nil, errors.New("invalid composite result")
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	return compositeResult(ctx, vs, p.output, output, redactions)
}

func compositeResult(ctx context.Context, vs config.VirtualServer, schema *toolschema.Compiled, output json.RawMessage, redactions *int) (json.RawMessage, error) {
	raw, err := (restapi.OperationResult{Value: output}).MCP()
	if err != nil {
		return nil, err
	}
	if vs.PII != nil {
		var n int
		raw, n, err = vs.PII.MaskJSON(raw)
		if err != nil {
			return nil, errors.New("composite masking failed")
		}
		*redactions += n
	}
	if !validCompositeResult(schema, raw) {
		return nil, errors.New("invalid composite result")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return raw, nil
}

// A text-only client must see the same validated document. Masking the JSON
// encoded text can invalidate it or change it differently from structuredContent.
func validCompositeResult(schema *toolschema.Compiled, raw json.RawMessage) bool {
	var envelope struct {
		Structured json.RawMessage `json:"structuredContent"`
		Content    []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &envelope) != nil || len(envelope.Content) != 1 || len(envelope.Structured) == 0 || schema.Validate(envelope.Structured) != nil {
		return false
	}
	text := []byte(envelope.Content[0].Text)
	if bytes.Equal(text, envelope.Structured) {
		return true
	}
	if !json.Valid(text) {
		return false
	}
	var a, b any
	left, right := json.NewDecoder(bytes.NewReader(envelope.Structured)), json.NewDecoder(bytes.NewReader(text))
	left.UseNumber()
	right.UseNumber()
	return left.Decode(&a) == nil && right.Decode(&b) == nil && reflect.DeepEqual(a, b)
}

// The logical step always has metadata when journaling is active. Optional
// protocol evidence is a child of the step and retains its own HTTP outcome.
func (h *Handler) dependencyStep(ctx context.Context, vs config.VirtualServer, owner Owner, up config.Upstream, name string, dependency *restapi.PreparedDependency, quota composite.Quota, input json.RawMessage, take func(context.Context, int) error) (out json.RawMessage, err error) {
	var e audit.Event
	if runtime, ok := h.Audit.(*audit.Runtime); ok {
		ctx, e, err = runtime.AdmitStep(ctx, up.Slug, up.AuditDomain, name)
		if err != nil {
			return nil, err
		}
		start := time.Now()
		defer func() {
			e.DurationMS = int(time.Since(start).Milliseconds())
			e.Status = "error"
			if err == nil && out != nil {
				e.Status = "ok"
			} else if errors.Is(err, errAuthorizationChanged) || errors.As(err, new(*stepLimitError)) {
				e.Status = "denied"
				if limited, ok := err.(*stepLimitError); ok {
					e.Reason = limited.Error()
				}
			}
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), audit.WriteTimeout)
			defer cancel()
			if failure := runtime.Complete(end, e); failure != nil {
				out, err = nil, failure
			}
		}()
	}
	release, err := h.admitTarget(ctx, up.Tenant, up.ID, quota)
	if err != nil {
		return nil, err
	}
	defer release()
	var failed bool
	err = h.runREST(ctx, up, name, input, restIdentity(owner, up.Tenant, vs.Slug), func(result restapi.OperationResult) error {
		failed = result.IsError()
		if failed {
			return nil
		}
		var encodeErr error
		out, encodeErr = json.Marshal(result.Value)
		return encodeErr
	})
	if err != nil {
		return nil, err
	}
	if failed {
		return nil, errors.New("dependency failed")
	}
	if vs.PII != nil {
		out, e.Redactions, err = vs.PII.MaskJSON(out)
		if err != nil {
			return nil, errors.New("dependency masking failed")
		}
	}
	if err := take(ctx, len(out)); err != nil {
		return nil, err
	}
	if err := dependency.ValidateProjected(out); err != nil {
		return nil, err
	}
	return out, nil
}
