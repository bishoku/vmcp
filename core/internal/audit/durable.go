package audit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const WriteTimeout = 5 * time.Second

// DurableRecorder acknowledges PostgreSQL admission before external side effects.
// Outcomes are separate facts; an absent outcome means unknown, never success.
type DurableRecorder interface {
	Recorder
	Admit(context.Context, Event) (Event, error)
	Complete(context.Context, Event) error
}

// NewID produces server-owned UUIDs, never secrets or caller-supplied correlation text.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var tracePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// TraceID accepts only the trace ID from a valid version-00 W3C traceparent.
func TraceID(parent string) string {
	parts := strings.Split(parent, "-")
	if len(parts) != 4 || parts[0] != "00" || !tracePattern.MatchString(parts[1]) || parts[1] == strings.Repeat("0", 32) || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return ""
	}
	for _, v := range []string{parts[2], parts[3]} {
		for _, c := range v {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return ""
			}
		}
	}
	if parts[2] == strings.Repeat("0", 16) {
		return ""
	}
	return parts[1]
}

func Prepare(e Event) (Event, error) {
	if err := e.Access.validate(); err != nil {
		return e, err
	}
	e.Access = e.Access.Clone()
	if e.Access != nil {
		if e.Revision == 0 {
			e.Revision = e.Access.Revision
		}
		if e.Revision != e.Access.Revision {
			return e, errors.New("audit revision differs from pinned context")
		}
	}
	var err error
	if e.EventID == "" {
		e.EventID, err = NewID()
		if err != nil {
			return e, err
		}
	}
	if !uuidPattern.MatchString(e.EventID) {
		return e, errors.New("invalid audit event ID")
	}
	for _, id := range []string{e.OperationID, e.RequestID} {
		if id != "" && !uuidPattern.MatchString(id) {
			return e, errors.New("invalid audit correlation ID")
		}
	}
	if e.TraceID != "" && !tracePattern.MatchString(e.TraceID) {
		return e, errors.New("invalid audit trace ID")
	}
	if e.RequestID == "" {
		e.RequestID, err = NewID()
		if err != nil {
			return e, err
		}
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	if e.Mode == "" {
		e.Mode = "strict"
	}
	if e.PayloadState == "" {
		e.PayloadState = "disabled"
	}
	if e.SchemaVersion == 0 {
		e.SchemaVersion = 1
	}
	if e.Stage == "" {
		e.Stage = "event"
	}
	switch e.Stage {
	case "event", "admission", "outcome", "mutation":
	default:
		return e, errors.New("invalid audit stage")
	}
	switch e.Status {
	case "started", "ok", "tool_error", "error", "denied":
	default:
		return e, errors.New("invalid audit status")
	}
	if (e.Stage == "admission" || e.Stage == "outcome") && e.OperationID == "" {
		return e, errors.New("audit lifecycle requires operation ID")
	}
	if e.Stage == "admission" && e.Status != "started" || e.Stage == "outcome" && e.Status == "started" {
		return e, errors.New("invalid audit lifecycle status")
	}
	if e.Action == "" {
		e.Action = e.Method
	}
	for _, v := range []string{e.VirtualServer, e.AgentKey, e.ClientIP, e.Subject, e.Method, e.Tool, e.Upstream, e.Reason, e.ActorType, e.ActorID, e.Issuer, e.Action, e.Target, e.ConversationID, e.RootConversationID, e.TurnID, e.ConversationGroupID, e.CorrelationStatus} {
		if len(v) > 2048 {
			return e, errors.New("audit metadata too long")
		}
	}
	return e, nil
}

// Sink is implemented by pools and transactions. Insert requires a caller-owned
// transaction for atomic event, provenance and encrypted payload persistence.
type Sink interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func transient(err error) bool {
	if isolateEvent(err) {
		return false
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return strings.HasPrefix(pe.Code, "08") || pe.Code == "40001" || pe.Code == "40P01" || pe.Code == "57P01" || pe.Code == "57P02" || pe.Code == "57P03" || pe.Code == "53300"
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// Counters describe process-local failures. Durable incomplete operations are queried separately.
type Counters struct {
	PayloadsOmitted         int64   `json:"payloadsOmitted"`
	QueueWaitNanos          int64   `json:"strictQueueWaitNanos"`
	Dequeued                int64   `json:"strictDequeued"`
	Batches                 int64   `json:"strictBatches"`
	FailedOutcomes          int64   `json:"strictFailedOutcomes"`
	PolicyRevision          int64   `json:"policyRevision"`
	PendingBytes            int64   `json:"pendingBytes"`
	Mode                    string  `json:"mode"`
	BlockedAdmissions       int64   `json:"blockedAdmissions"`
	FailedWrites            int64   `json:"failedWrites"`
	DeadLetters             int64   `json:"deadLetters"`
	Dropped                 int64   `json:"dropped"`
	Pending                 int64   `json:"pending"`
	OldestPendingAgeSeconds float64 `json:"oldestPendingAgeSeconds"`
}
type persistReq struct {
	queued   time.Time
	parent   trace.SpanContext
	event    Event
	reserved int64
	done     chan error
}

type Durable struct {
	Pool                                         *pgxpool.Pool
	Log                                          *slog.Logger
	write                                        func(context.Context, Event) error
	blocked, failed, dead                        atomic.Int64
	batchMu                                      sync.Mutex
	flushing                                     bool
	pendingBatch                                 []*persistReq
	queuedBytes                                  atomic.Int64
	waitNanos, dequeued, batches, failedOutcomes atomic.Int64
}

func NewDurable(pool *pgxpool.Pool, log *slog.Logger) *Durable { return &Durable{Pool: pool, Log: log} }
func (d *Durable) Stats() Counters {
	return Counters{QueueWaitNanos: d.waitNanos.Load(), Dequeued: d.dequeued.Load(), Batches: d.batches.Load(), FailedOutcomes: d.failedOutcomes.Load(), Mode: "strict", PendingBytes: d.queuedBytes.Load(), BlockedAdmissions: d.blocked.Load(), FailedWrites: d.failed.Load(), DeadLetters: d.dead.Load()}
}

var errQueueFull = errors.New("strict audit queue capacity exceeded")

const (
	strictQueueBytes int64 = 32 << 20
	// Leave room for several large completions when new work fills the queue.
	// Shared byte headroom does not guarantee capacity for every in-flight call.
	outcomeReserveBytes int64 = 4 << 20
)

// Charge queued and currently flushing events against the same limit.
// Reject without a transient overcharge that could block a racing outcome.
func (d *Durable) reserve(stage string, size int64) bool {
	limit := strictQueueBytes
	if stage != "outcome" {
		limit -= outcomeReserveBytes
	}
	for {
		used := d.queuedBytes.Load()
		if size <= 0 || size > limit-used {
			return false
		}
		if d.queuedBytes.CompareAndSwap(used, used+size) {
			return true
		}
	}
}

func (d *Durable) groupPersist(ctx context.Context, e Event) error {
	if d.Pool == nil {
		return Persist(ctx, d.Pool, e)
	}
	size := eventQueueBytes(e)
	if !d.reserve(e.Stage, size) {
		return errQueueFull
	}
	e.RawPayload = nil
	e.Policy = nil
	req := &persistReq{queued: time.Now(), parent: trace.SpanContextFromContext(ctx), event: e, done: make(chan error, 1), reserved: size}
	d.batchMu.Lock()
	d.pendingBatch = append(d.pendingBatch, req)
	if d.flushing {
		d.batchMu.Unlock()
		select {
		case err := <-req.done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	d.flushing = true
	d.batchMu.Unlock()

	go func() { defer lifecycle.Guard(ctx, "strict audit batch"); d.flushPendingBatches() }()

	select {
	case err := <-req.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Always make progress for a single oversized event within the queue limit.
func strictGroupSize(queue []*persistReq) int {
	var bytes int64
	for i, r := range queue {
		if i == 64 || (i > 0 && bytes+r.reserved > batchTargetBytes) {
			return i
		}
		bytes += r.reserved
	}
	return len(queue)
}

func (d *Durable) flushPendingBatches() {
	for {
		runtime.Gosched()
		d.batchMu.Lock()
		if len(d.pendingBatch) == 0 {
			d.flushing = false
			d.batchMu.Unlock()
			return
		}
		n := strictGroupSize(d.pendingBatch)
		batch := make([]*persistReq, n)
		copy(batch, d.pendingBatch[:n])
		clear(d.pendingBatch[:n]) // Release completed payload references in the backing array.
		d.pendingBatch = d.pendingBatch[n:]
		d.batchMu.Unlock()

		now := time.Now()
		var wait int64
		for _, r := range batch {
			if !r.queued.IsZero() {
				wait += now.Sub(r.queued).Nanoseconds()
			}
		}
		d.waitNanos.Add(wait)
		d.dequeued.Add(int64(n))
		d.batches.Add(1)
		if len(batch) == 1 {
			bctx, cancel := context.WithTimeout(trace.ContextWithSpanContext(context.Background(), batch[0].parent), WriteTimeout)
			err := Persist(bctx, d.Pool, batch[0].event)
			cancel()
			d.queuedBytes.Add(-batch[0].reserved)
			batch[0].done <- err
			continue
		}

		bctx, cancel := context.WithTimeout(context.Background(), WriteTimeout)
		var links []trace.Link
		for _, req := range batch {
			if req.parent.IsSampled() {
				links = append(links, trace.Link{SpanContext: req.parent})
			}
		}
		var span trace.Span
		if len(links) > 0 {
			bctx, span = otel.Tracer("vmcp/audit").Start(bctx, "audit batch write", trace.WithLinks(links...))
		}
		write := func(ctx context.Context, group []*persistReq) error { return persistBatch(ctx, d.Pool, group) }
		err := write(bctx, batch)
		resolveGroup(bctx, batch, err, write, func(group []*persistReq, result error) {
			for _, r := range group {
				d.queuedBytes.Add(-r.reserved)
				r.done <- result
			}
		})
		if span != nil {
			if err != nil {
				span.SetStatus(codes.Error, "database operation failed")
			}
			span.End()
		}
		cancel()
	}
}

func (d *Durable) persist(ctx context.Context, e Event) error {
	ctx, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()
	write := d.write
	if write == nil {
		write = d.groupPersist
	}
	delay := 25 * time.Millisecond
	for {
		err := write(ctx, e)
		if err == nil {
			return nil
		}
		d.failed.Add(1)
		// Do not accumulate waiting callers outside the bounded queue. Already
		// dispatched operations retain their retry budget for the outcome.
		if e.Stage == "admission" && errors.Is(err, errQueueFull) {
			return err
		}
		if !transient(err) {
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				d.dead.Add(1)
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 250*time.Millisecond)
	}
}
func (d *Durable) Admit(ctx context.Context, e Event) (Event, error) {
	e.Stage = "admission"
	e.Status = "started"
	var err error
	if e.OperationID == "" {
		e.OperationID, err = NewID()
	}
	if e.RequestID == "" {
		e.RequestID = e.OperationID
	}
	if err == nil {
		e, err = Prepare(e)
	}
	if err == nil {
		err = d.persist(ctx, e)
	}
	if err != nil {
		d.blocked.Add(1)
		if d.Log != nil {
			d.Log.ErrorContext(ctx, "audit admission blocked", "operation_id", e.OperationID)
		}
	}
	return e, err
}
func (d *Durable) Complete(ctx context.Context, e Event) (result error) {
	defer func() {
		if result != nil {
			d.failedOutcomes.Add(1)
		}
	}()
	if e.OperationID == "" {
		return errors.New("audit outcome requires an admission")
	}
	e.Stage = "outcome"
	// Stable outcome identity makes retries across recorder/process instances idempotent.
	e.EventID = OutcomeID(e.OperationID)
	e.Time = time.Now().UTC()
	e, err := Prepare(e)
	if err != nil {
		return err
	}
	return d.persist(ctx, e)
}

// Record is for standalone denials. Protected actions use Admit and Complete instead.
func (d *Durable) Record(e Event) {
	d.RecordContext(context.Background(), e)
}
func (d *Durable) RecordContext(ctx context.Context, e Event) {
	e, err := Prepare(e)
	if err == nil {
		err = d.persist(context.WithoutCancel(ctx), e)
	}
	if err != nil && d.Log != nil {
		d.Log.ErrorContext(ctx, "audit event unavailable", "event_id", e.EventID)
	}
}

type PendingStatus struct {
	Incomplete                 int64   `json:"incomplete"`
	OldestIncompleteAgeSeconds float64 `json:"oldestIncompleteAgeSeconds"`
}

// Both branches count the exact same unmatched admissions in one snapshot.
// Visibility statistics only choose the access path. Fresh journals favor
// the parallel anti-join. On mostly all-visible pages the unique lifecycle
// index can group pairs without reading the wide event rows. Fetch timestamps
// only for unmatched admissions. Outcome-only relax rows never count.
const mostlyVisible = `(SELECT relpages>0 AND relallvisible>=0.9*relpages FROM pg_catalog.pg_class WHERE oid='audit_events'::regclass)`
const pendingSQL = `SELECT count(*),COALESCE(EXTRACT(EPOCH FROM now()-min(ts)),0)::float8 FROM (
 SELECT a.ts FROM audit_events a WHERE NOT ` + mostlyVisible + ` AND a.stage='admission'
 AND NOT EXISTS(SELECT FROM audit_events o WHERE o.operation_id=a.operation_id AND o.stage='outcome')
 UNION ALL
 SELECT a.ts FROM (SELECT operation_id FROM audit_events WHERE stage IN ('admission','outcome')
 GROUP BY operation_id HAVING count(*)=1 AND bool_or(stage='admission') ORDER BY operation_id) missing
 CROSS JOIN LATERAL (SELECT ts FROM audit_events WHERE operation_id=missing.operation_id AND stage='admission' LIMIT 1) a
 WHERE ` + mostlyVisible + `) pending`

func Pending(ctx context.Context, pool *pgxpool.Pool) (PendingStatus, error) {
	var status PendingStatus
	ctx, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()
	err := pool.QueryRow(ctx, pendingSQL).Scan(&status.Incomplete, &status.OldestIncompleteAgeSeconds)
	return status, err
}

// Transaction metadata follows the authorized HTTP request into Store.Do.
type transactionKey struct{}

func WithTransaction(ctx context.Context, e Event) context.Context {
	return context.WithValue(ctx, transactionKey{}, e)
}
func Transaction(ctx context.Context) (Event, bool) {
	e, ok := ctx.Value(transactionKey{}).(Event)
	return e, ok
}

// Service supplies uniform lifecycle and diagnostic hooks for both modes.
type Service interface {
	Recorder
	Stats() Counters
	Done() <-chan struct{}
}

var synchronousDone = func() <-chan struct{} { ch := make(chan struct{}); close(ch); return ch }()

func (d *Durable) Done() <-chan struct{} { return synchronousDone }
func NewService(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, mode string) (Service, error) {
	mode, err := DeploymentMode(mode)
	if err != nil {
		return nil, err
	}
	if mode == "strict" {
		return NewDurable(pool, log), nil
	}
	return NewWriter(ctx, pool, log), nil
}

type traceKey struct{}

func WithTrace(ctx context.Context, parent string) context.Context {
	return context.WithValue(ctx, traceKey{}, TraceID(parent))
}
func TraceFrom(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		return sc.TraceID().String()
	}
	v, _ := ctx.Value(traceKey{}).(string)
	return v
}

func ValidID(id string) bool { return uuidPattern.MatchString(id) }

// WithFailureReporter exposes transaction-local audit failures to the owning process.
type failureReporterKey struct{}

func WithFailureReporter(ctx context.Context, report func(error)) context.Context {
	return context.WithValue(ctx, failureReporterKey{}, report)
}
func ReportTransactionFailure(ctx context.Context, err error) {
	if report, ok := ctx.Value(failureReporterKey{}).(func(error)); ok {
		report(err)
	}
}
func (d *Durable) ReportWriteFailure(err error) {
	d.failed.Add(1)
	if !transient(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		d.dead.Add(1)
	}
}

func OutcomeID(operation string) string {
	digest := sha256.Sum256([]byte("vmcp.audit.outcome:" + operation))
	digest[6] = (digest[6] & 15) | 128
	digest[8] = (digest[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}
