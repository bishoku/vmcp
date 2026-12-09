package audit

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Runtime keeps a stable recorder while settings change. Each admitted operation
// retains its immutable settings; switching modes never rewrites an in-flight call.
var ErrUnavailable = errors.New("audit persistence unavailable")

type Runtime struct {
	Strict   *Durable
	Relax    *Writer
	Box      *secrets.Box
	fallback string
	current  atomic.Pointer[Settings]
}

// DeploymentMode applies only when the stored policy has no explicit mode.
func DeploymentMode(value string) (string, error) {
	switch value {
	case "", "relax", "best_effort":
		return "relax", nil
	case "strict":
		return "strict", nil
	default:
		return "", errors.New("VMCP_AUDIT_MODE must be strict, relax or best_effort")
	}
}

func NewRuntime(ctx context.Context, pool *pgxpool.Pool, box *secrets.Box, log *slog.Logger, fallback string) *Runtime {
	fallback, err := DeploymentMode(fallback)
	if err != nil {
		fallback = "strict"
	}
	r := &Runtime{Strict: NewDurable(pool, log), Relax: NewWriter(ctx, pool, log), Box: box, fallback: fallback}
	s := DefaultSettings()
	r.current.Store(&s)
	return r
}
func (r *Runtime) SetSettings(s Settings) {
	s = s.Normalize()
	for {
		old := r.current.Load()
		if old.Revision > s.Revision {
			return
		}
		if r.current.CompareAndSwap(old, &s) {
			return
		}
	}
}
func (r *Runtime) Settings() Settings { return *r.current.Load() }
func (r *Runtime) Pin(e Event) Event {
	e.Access = e.Access.Clone()
	if e.Policy == nil {
		s := r.Settings()
		e.Policy = &s
	}
	normalized := e.Policy.Normalize()
	e.Policy = &normalized
	e.Mode = e.Policy.Mode
	if e.Mode == "" {
		e.Mode = r.fallback
	}
	e.PolicyRevision = e.Policy.Revision
	return e
}

// Every entry point pins once before preparation, including the failure path.
func (r *Runtime) preparePinned(e Event) (Event, error) {
	var err error
	e, err = Prepare(e)
	if err != nil {
		return e, err
	}
	c := e.capture(e.Scope)
	if e.Direction == "" || (e.Direction == "request" && !c.Request) || (e.Direction == "response" && !c.Response) {
		e.PayloadOriginalBytes = 0
		e.RawPayloadBytes = 0
		e.PayloadStoredBytes = 0
		e.PayloadRedactions = 0
		e.PayloadExpiresAt = time.Time{}
		e.RawPayload = nil
		e.PayloadState = "disabled"
		e.Ciphertext = nil
		return e, nil
	}
	p, err := PreviewPayload(*e.Policy, e.Scope, e.Direction, e.VirtualServer, e.Upstream, e.RawPayload)
	// Never retain caller-owned buffers or raw values in an asynchronous queue.
	e.RawPayload = nil
	e.Ciphertext = nil
	if err != nil {
		return e, err
	}
	e.PayloadState = p.State
	e.PayloadOriginalBytes = max(p.OriginalBytes, e.RawPayloadBytes)
	e.RawPayloadBytes = 0
	e.PayloadStoredBytes = p.StoredBytes
	e.PayloadRedactions = p.Redactions
	if len(p.Content) > 0 {
		if r.Box == nil {
			return e, errors.New("audit encryption unavailable")
		}
		e.Ciphertext, err = r.Box.SealBound(packPayload(p.Content), e.EventID, "audit.payload")
		e.PayloadExpiresAt = time.Now().UTC().Add(time.Duration(e.Policy.RetentionDays) * 24 * time.Hour)
	}
	return e, err
}
func (r *Runtime) Admit(ctx context.Context, e Event) (Event, error) {
	e = r.Pin(e)
	if e.OperationID == "" {
		id, err := NewID()
		if err != nil {
			return e, err
		}
		e.OperationID = id
	}
	if e.RequestID == "" {
		e.RequestID = e.OperationID
	}
	e.Stage = "admission"
	e.Status = "started"
	e.Direction = "request"
	prepared, err := r.preparePinned(e)
	if err != nil {
		return e, r.failure(e, err)
	}
	if prepared.Mode == "relax" {
		r.Relax.RecordContext(ctx, prepared)
		return prepared, nil
	}
	admitted, err := r.Strict.Admit(ctx, prepared)
	if err != nil {
		return admitted, ErrUnavailable
	}
	return admitted, nil
}
func (r *Runtime) Complete(ctx context.Context, e Event) error {
	e = r.Pin(e)
	e.Stage = "outcome"
	e.EventID = OutcomeID(e.OperationID)
	e.Time = time.Now().UTC()
	e.Direction = "response"
	p, err := r.preparePinned(e)
	if err != nil {
		return r.failure(e, err)
	}
	if p.Mode == "relax" {
		r.Relax.RecordContext(ctx, p)
		return nil
	}
	if err := r.Strict.Complete(ctx, p); err != nil {
		return ErrUnavailable
	}
	return nil
}
func (r *Runtime) Record(e Event) {
	r.RecordContext(context.Background(), e)
}
func (r *Runtime) RecordContext(ctx context.Context, e Event) {
	e = r.Pin(e)
	p, err := r.preparePinned(e)
	if err != nil {
		_ = r.failure(e, err)
		return
	}
	if p.Mode == "relax" {
		r.Relax.RecordContext(ctx, p)
	} else {
		r.Strict.RecordContext(ctx, p)
	}
}
func (r *Runtime) failure(e Event, err error) error {
	if e.Mode == "relax" {
		r.Relax.dead.Add(1)
		r.Relax.dropped.Add(1)
		return nil
	}
	r.Strict.ReportWriteFailure(err)
	return ErrUnavailable
}
func (r *Runtime) Stats() Counters {
	s := r.Strict.Stats()
	b := r.Relax.Stats()
	settings := r.Settings()
	s.Mode = settings.Mode
	if s.Mode == "" {
		s.Mode = r.fallback
	}
	s.PolicyRevision = settings.Revision
	s.PendingBytes += r.Relax.pendingBytes.Load()
	s.Dropped = b.Dropped
	s.PayloadsOmitted = b.PayloadsOmitted
	s.FailedWrites += b.FailedWrites
	s.DeadLetters += b.DeadLetters
	s.Pending = b.Pending
	s.OldestPendingAgeSeconds = b.OldestPendingAgeSeconds
	return s
}
func (r *Runtime) Done() <-chan struct{}        { return r.Relax.Done() }
func (r *Runtime) ReportWriteFailure(err error) { r.Strict.ReportWriteFailure(err) }

// Mutation is called before committing in strict mode, after committing in relax.
func (r *Runtime) Mutation(ctx context.Context, e Event, tx Sink) error {
	e = r.Pin(e)
	e.EventID = ""
	e.Stage = "mutation"
	e.Status = "ok"
	e.Direction = ""
	e.RawPayload = nil
	e.Ciphertext = nil
	p, err := r.preparePinned(e)
	if err != nil {
		return r.failure(e, err)
	}
	if p.Mode == "relax" {
		r.Relax.RecordContext(ctx, p)
		return nil
	}
	return Insert(ctx, tx, p)
}

type operationContext struct {
	runtime *Runtime
	base    Event
}
type operationKey struct{}

func WithOperation(ctx context.Context, r *Runtime, e Event) context.Context {
	// Descendants inherit identity and policy, never the parent payload.
	e.RawPayload = nil
	e.RawPayloadBytes = 0
	e.Ciphertext = nil
	e.PayloadExpiresAt = time.Time{}
	return context.WithValue(ctx, operationKey{}, operationContext{r, r.Pin(e)})
}
func InheritOperation(ctx context.Context, e Event) Event {
	if op, ok := ctx.Value(operationKey{}).(operationContext); ok {
		e.Policy = op.base.Policy
		e.Mode = op.base.Mode
		e.PolicyRevision = op.base.PolicyRevision
		e.Access = op.base.Access.Clone()
		e.Revision = op.base.Revision
	}
	return e
}
func RuntimeFrom(ctx context.Context) *Runtime {
	op, _ := ctx.Value(operationKey{}).(operationContext)
	return op.runtime
}

func WithUpstream(ctx context.Context, slug string) context.Context {
	if op, ok := ctx.Value(operationKey{}).(operationContext); ok {
		op.base.Upstream = slug
		return context.WithValue(ctx, operationKey{}, op)
	}
	return ctx
}

// Write acknowledges a standalone fact in strict mode and only offers it to the
// bounded queue in relax mode. Unlike Record, callers can enforce its result.
func (r *Runtime) Write(ctx context.Context, e Event) error {
	e = r.Pin(e)
	p, err := r.preparePinned(e)
	if err != nil {
		return r.failure(e, err)
	}
	if p.Mode == "relax" {
		r.Relax.RecordContext(ctx, p)
		return nil
	}
	if err := Persist(ctx, r.Strict.Pool, p); err != nil {
		r.Strict.ReportWriteFailure(err)
		return ErrUnavailable
	}
	return nil
}
