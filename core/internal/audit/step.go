package audit

import (
	"context"
	"time"
)

// AdmitStep journals a logical dependency even when protocol capture is off.
// Start with fresh event state so payload, redactions and admission identifiers
// cannot leak from the caller. Keep the actual provider's access domain.
func (r *Runtime) AdmitStep(ctx context.Context, slug string, domain AccessDomain, tool string) (context.Context, Event, error) {
	ctx = WithProvider(ctx, slug, domain)
	op, ok := ctx.Value(operationKey{}).(operationContext)
	if !ok || op.runtime != r || op.base.OperationID == "" {
		return ctx, Event{}, ErrUnavailable
	}
	p := op.base
	e := InheritOperation(ctx, Event{
		IDs: p.IDs, RequestID: p.RequestID, ParentOperationID: p.OperationID, TraceID: p.TraceID,
		VirtualServer: p.VirtualServer, AgentKey: p.AgentKey, ActorType: p.ActorType, ActorID: p.ActorID,
		Issuer: p.Issuer, Subject: p.Subject, ClientIP: p.ClientIP, Time: time.Now().UTC(),
		Scope: "upstream", Boundary: "upstream", Action: "composite/step", Method: "composite/step",
		Target: slug, Upstream: slug, Tool: tool,
	})
	admitted, err := r.Admit(ctx, e)
	if err != nil {
		return ctx, Event{}, err
	}
	return WithOperation(ctx, r, admitted), admitted, nil
}
