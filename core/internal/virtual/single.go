package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

// C1 pins one edge to an immutable snapshot. Only tests install a publication.
// The guest can select a logical name and arguments, never a destination.
// Splitting the guest at the call makes a second dispatch or swallowed denial impossible.
type singleBinding struct {
	server, parent, tool, digest, revision string
	dependency, upstream, operation        string
}
type singlePublication struct {
	snapshot *config.Snapshot
	binding  singleBinding
	grant    *singleBinding
	request  func(json.RawMessage) (string, json.RawMessage, error)
	result   func(json.RawMessage) (json.RawMessage, error)
}

func (h *Handler) callSingle(ctx context.Context, snap *config.Snapshot, vs config.VirtualServer, owner Owner, vt config.VirtualTool, args, meta json.RawMessage, incoming http.Header) (json.RawMessage, error) {
	denied := rejectDispatch(http.StatusForbidden, "dependency unavailable")
	p := h.composite
	if p == nil || p.snapshot != snap || p.grant == nil || *p.grant != p.binding || p.request == nil || p.result == nil {
		return nil, denied
	}
	b := p.binding
	if b.server != vs.Slug || b.parent != vt.UpstreamID || b.tool != vt.UpstreamName ||
		b.digest == "" || b.revision == "" || b.dependency == "" || b.upstream == "" || b.operation == "" {
		return nil, denied
	}
	up, ok := snap.Upstreams[b.upstream]
	if !ok || up.ID != b.upstream || up.Kind != "rest" || up.REST == nil || up.Tenant == "" || up.Tenant != snap.Upstreams[b.parent].Tenant {
		return nil, denied
	}
	op := up.REST.Operations[b.operation]
	plan, err := snap.InvocationPlan(up.ID, b.operation)
	r := plan.Rule
	if err != nil || op == nil || !op.Definition.Enabled || op.Definition.Method != http.MethodGet || !op.Definition.ReadOnly ||
		r.ReadOnly == nil || !*r.ReadOnly || r.Identity != nil || r.StepUp != nil || len(r.ApprovalServices) != 0 {
		return nil, denied
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	name, input, err := p.request(args)
	if err != nil || name != b.dependency || !json.Valid(input) {
		return nil, denied
	}
	if vs.PII != nil && vs.PII.MaskArguments {
		input, _, err = vs.PII.MaskJSON(input)
		if err != nil {
			return nil, denied
		}
	}
	target, err := prepareTarget(up, meta, incoming)
	if err != nil {
		return nil, denied
	}
	// Replace target headers and meta while retaining the parent guard and deadline.
	ctx, cancel := target.bind(ctx)
	defer cancel()
	projected, err := h.singleStep(ctx, vs, owner, up, b.operation, input)
	if err != nil {
		return nil, err
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	output, err := p.result(projected)
	if err != nil || !json.Valid(output) {
		return nil, errors.New("invalid composite result")
	}
	if err := checkAuthorization(ctx); err != nil {
		return nil, err
	}
	return (restapi.OperationResult{Value: output}).MCP()
}

// The logical step always has metadata when journaling is active. Optional
// protocol evidence is a child of the step and retains its own HTTP outcome.
func (h *Handler) singleStep(ctx context.Context, vs config.VirtualServer, owner Owner, up config.Upstream, name string, input json.RawMessage) (out json.RawMessage, err error) {
	if runtime, ok := h.Audit.(*audit.Runtime); ok {
		var e audit.Event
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
			} else if errors.Is(err, errAuthorizationChanged) {
				e.Status = "denied"
			}
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), audit.WriteTimeout)
			defer cancel()
			if failure := runtime.Complete(end, e); failure != nil {
				out, err = nil, failure
			}
		}()
	}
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
		out, _, err = vs.PII.MaskJSON(out)
		if err != nil {
			return nil, errors.New("dependency masking failed")
		}
	}
	return out, nil
}
