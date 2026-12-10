package audit

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/bishoku/vmcp/core/internal/mcp"
)

// Observation is one actual protocol attempt. Each retry has its own
// admission and outcome under the originating operation.
type Observation struct {
	step     *relaxedStep
	runtime  *Runtime
	admitted Event
	start    time.Time
}

// ProtocolOutcome is independent of payload encoding. HTTP status describes
// the provider response even when a later projection fails.
type ProtocolOutcome struct {
	ToolError  bool `json:"isError"`
	HTTPStatus int  `json:"statusCode"`
}

func observationScope(op operationContext) string {
	if op.runtime == nil || op.base.Policy == nil {
		return ""
	}
	scope := "upstream"
	if op.base.Scope == "system" {
		scope = "system"
	}
	c := op.base.Policy.Scopes[scope]
	if !c.Request && !c.Response {
		return ""
	}
	return scope
}

// BeginObservation returns nil when the pinned policy requires no protocol
// evidence. Build params only when needed and never include raw credentials or headers.
func BeginObservation(ctx context.Context, method string, params func() any) (*Observation, error) {
	op, _ := ctx.Value(operationKey{}).(operationContext)
	if step, ok := ctx.Value(stepKey{}).(*relaxedStep); ok {
		if step.admitted.OperationID != "" {
			return nil, errors.New("duplicate REST dispatch for composite step")
		}
		var raw json.RawMessage
		if step.base.capture("upstream").Request {
			var err error
			raw, err = json.Marshal(params())
			if err != nil {
				return nil, err
			}
		}
		if err := step.admit(ctx, op.runtime, method, raw); err != nil {
			return nil, err
		}
		return &Observation{step: step, admitted: step.admitted, runtime: op.runtime}, nil
	}
	scope := observationScope(op)
	if scope == "" {
		return nil, nil
	}
	var raw json.RawMessage
	if op.base.capture(scope).Request {
		var err error
		raw, err = json.Marshal(params())
		if err != nil {
			return nil, errors.New("audit request serialization failed")
		}
	}
	e := op.base
	e.ParentOperationID = e.OperationID
	e.OperationID = ""
	e.EventID = ""
	e.Scope = scope
	e.Boundary = "upstream"
	e.Action = method
	e.Method = method
	e.Time = time.Now().UTC()
	e.RawPayload = raw
	e.RawPayloadBytes = 0
	admitted, err := op.runtime.Admit(ctx, e)
	if err != nil {
		return nil, err
	}
	// The writer owns the admission evidence. Do not keep a second reference
	// to its ciphertext while waiting for the provider.
	admitted.Ciphertext = nil
	admitted.PayloadExpiresAt = time.Time{}
	return &Observation{runtime: op.runtime, admitted: admitted, start: time.Now()}, nil
}

func (o *Observation) Complete(ctx context.Context, state ProtocolOutcome, result json.RawMessage, callErr error) error {
	e := o.admitted
	e.Status = "ok"
	e.RawPayload = result
	if state.ToolError {
		e.Status = "tool_error"
	}
	if state.HTTPStatus >= 400 {
		e.Status = "error"
	}
	if callErr != nil {
		e.Status = "error"
		var rpcErr *mcp.Error
		if errors.As(callErr, &rpcErr) {
			e.RawPayload, _ = json.Marshal(map[string]any{"error": rpcErr})
		} else {
			e.RawPayload, _ = json.Marshal(map[string]string{"error": "upstream operation failed"})
		}
	}
	if o.step != nil {
		o.step.detail.HTTPStatus = state.HTTPStatus
		if o.WantsResponse() {
			o.step.response = e.RawPayload
		}
		return nil
	}
	e.DurationMS = int(time.Since(o.start).Milliseconds())
	completion, cancel := context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
	defer cancel()
	return o.runtime.Complete(completion, e)
}

// Observe adapts JSON-RPC results to the common attempt lifecycle.
func Observe(ctx context.Context, method string, params any) (func(json.RawMessage, error) error, error) {
	o, err := BeginObservation(ctx, method, func() any { return params })
	if err != nil {
		return nil, err
	}
	if o == nil {
		return func(json.RawMessage, error) error { return nil }, nil
	}
	return func(result json.RawMessage, callErr error) error {
		var state ProtocolOutcome
		if callErr == nil && json.Unmarshal(result, &state) != nil {
			state = ProtocolOutcome{}
		}
		return o.Complete(ctx, state, result, callErr)
	}, nil
}
