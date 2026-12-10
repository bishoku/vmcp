package audit

import (
	"context"
	"encoding/json"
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
	e.LimitProvider(e.Policy.Local[domain.ResourceID].Tools[tool])
	if p.Mode == "relax" {
		// One synchronous REST dispatch owns this state. Parallel dependencies
		// each derive a separate context. Never mutate an event handed to the writer.
		return context.WithValue(ctx, stepKey{}, &relaxedStep{base: e, start: time.Now()}), e, nil
	}
	admitted, err := r.Admit(ctx, e)
	if err != nil {
		return ctx, Event{}, err
	}
	return WithOperation(ctx, r, admitted), admitted, nil
}

// StepDetail contains only bounded protocol metadata. An absent status does
// not imply that the provider did not receive a dispatched request.
type StepDetail struct {
	Method     string `json:"method,omitempty"`
	Dispatched bool   `json:"dispatched"`
	OffsetUS   int64  `json:"offsetUs,omitempty"`
	DurationUS int64  `json:"durationUs,omitempty"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	FailedAt   string `json:"failedAt,omitempty"`
}

type stepKey struct{}
type relaxedStep struct {
	base, admitted   Event
	start, httpStart time.Time
	detail           StepDetail
	response         json.RawMessage
}

// Delay admission until the request is available, still before outbound I/O.
// On early rejection CompleteStep emits both records with no HTTP attempt.
func (s *relaxedStep) admit(ctx context.Context, r *Runtime, method string, raw json.RawMessage) error {
	e := s.base
	s.detail.Method = method
	snapshot := s.detail
	e.Step = &snapshot
	e.RawPayload = raw
	a, err := r.Admit(ctx, e)
	if err != nil {
		return err
	}
	a.Ciphertext = nil
	s.admitted = a
	return nil
}

func (o *Observation) WantsResponse() bool {
	if o.step != nil {
		return o.step.base.capture("upstream").Response
	}
	return o.admitted.capture(o.admitted.Scope).Response
}

// Measure from dispatch through response consumption, excluding token lookup
// and later masking. A transport error leaves delivery uncertain.
func (o *Observation) StartHTTP() {
	if o == nil || o.step == nil {
		return
	}
	s := o.step
	s.httpStart = time.Now()
	s.detail.Dispatched = true
	s.detail.OffsetUS = s.httpStart.Sub(s.start).Microseconds()
}
func (o *Observation) EndHTTP() {
	if o == nil || o.step == nil || o.step.httpStart.IsZero() {
		return
	}
	o.step.detail.DurationUS = time.Since(o.step.httpStart).Microseconds()
	o.step.httpStart = time.Time{}
}

func (r *Runtime) CompleteStep(ctx context.Context, e Event, stage string) error {
	s, ok := ctx.Value(stepKey{}).(*relaxedStep)
	if !ok {
		return r.Complete(ctx, e)
	}
	if s.admitted.OperationID == "" {
		if err := s.admit(ctx, r, "", nil); err != nil {
			return err
		}
	}
	e.OperationID = s.admitted.OperationID
	e.RequestID = s.admitted.RequestID
	detail := s.detail
	if e.Status != "ok" {
		detail.FailedAt = stage
	}
	e.Step = &detail
	e.RawPayload = s.response
	s.response = nil
	return r.Complete(ctx, e)
}
