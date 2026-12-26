// Package audit records operations and optional policy-masked payloads.
package audit

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/bishoku/vmcp/core/internal/correlation"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
)

// Event is one audited action. Payload is optional and never included in metadata queries.
type Event struct {
	virtualCapture, providerCapture *Capture
	parentSpan                      trace.SpanContext
	Access                          *AccessContext
	correlation.IDs
	Mode                 string
	PolicyRevision       int64
	Scope                string
	Boundary             string
	Direction            string
	ParentOperationID    string
	PayloadState         string
	PayloadOriginalBytes int
	PayloadStoredBytes   int
	PayloadRedactions    int
	// Policy and RawPayload are operation-local; only Ciphertext is persisted.
	Policy           *Settings
	RawPayload       []byte
	RawPayloadBytes  int
	Ciphertext       []byte
	PayloadExpiresAt time.Time

	EventID       string
	OperationID   string
	RequestID     string
	TraceID       string
	SchemaVersion int
	ActorType     string
	ActorID       string
	Issuer        string
	Action        string
	Target        string
	Revision      int64
	Stage         string
	Time          time.Time
	VirtualServer string
	AgentKey      string // key slug; empty on open servers or unknown keys
	ClientIP      string
	// Subject is the JWT "sub" of an OAuth-authenticated caller (AgentKey then holds "oauth:<binding>").
	Subject    string
	Method     string // e.g. tools/call, initialize
	Tool       string // exposed tool name
	Upstream   string
	Status     string // ok | tool_error | error | denied
	Reason     string
	Step       *StepDetail
	DurationMS int
	Redactions int // PII values masked in this call
}

// Recorder records standalone facts; strict implementations acknowledge storage synchronously.
type Recorder interface{ Record(Event) }

// Nop discards events.
type Nop struct{}

func (Nop) Record(Event) {}

// Writer batches events into Postgres on a background goroutine. When the buffer is
// full, events are dropped (and counted) rather than slowing agents down.
type Writer struct {
	pool         *pgxpool.Pool
	log          *slog.Logger
	ch           chan Event
	dropped      atomic.Int64
	omitted      atomic.Int64
	omitLarge    bool // protected by mu
	done         chan struct{}
	mu           sync.Mutex
	stopped      bool
	failed       atomic.Int64
	dead         atomic.Int64
	pending      atomic.Int64
	pendingBytes atomic.Int64
	// In-flight batch followed by buffered events, in channel order.
	// Protected by mu. Store only timestamps, never a second copy of payloads.
	pendingTimes    []int64
	write           func(context.Context, []Event) error
	shutdownTimeout time.Duration
}

const (
	bufferSize      = 4096
	relaxQueueBytes = 32 << 20
	// Leave room for metadata while slow payload writes drain. Separate low
	// thresholds avoid switching back to capture after every successful batch.
	omitAtBytes            = relaxQueueBytes / 2
	resumeAtBytes          = relaxQueueBytes / 4
	omitAtEvents           = bufferSize / 4
	resumeAtEvents         = bufferSize / 16
	PayloadOmittedOverload = "omitted_overload"
	batchSize              = 200
	// Flush large captures before the group consumes the queue budget.
	// A single final event may take a group over this soft threshold.
	batchTargetBytes = 2 << 20
	flushEvery       = time.Second
)

// NewWriter starts the background flusher; stop it by cancelling ctx, then wait on Done.
func NewWriter(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) *Writer {
	w := &Writer{pool: pool, log: log, ch: make(chan Event, bufferSize), done: make(chan struct{})}
	go func() { defer lifecycle.Guard(ctx, "audit writer"); w.run(ctx) }()
	return w
}

// Done is closed after the final flush.
func (w *Writer) Done() <-chan struct{} { return w.done }

// Dropped counts whole events lost by this writer. Payload omissions are separate.
func (w *Writer) Dropped() int64 { return w.dropped.Load() }

// Record queues an event.
func (w *Writer) Record(e Event) {
	w.RecordContext(context.Background(), e)
}
func (w *Writer) RecordContext(ctx context.Context, e Event) {
	e.parentSpan = trace.SpanContextFromContext(ctx)
	e.RawPayload = nil
	e.Policy = nil
	if e.Mode == "" {
		e.Mode = "relax"
	}
	var err error
	e, err = Prepare(e)
	if err != nil {
		w.dead.Add(1)
		w.dropped.Add(1)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		w.dropped.Add(1)
		return
	}
	used, pending := w.pendingBytes.Load(), w.pending.Load()
	size := eventQueueBytes(e)
	if w.omitLarge && used <= resumeAtBytes && pending <= resumeAtEvents {
		w.omitLarge = false
	}
	omitted := false
	// Small captures can resume as soon as they fit below both high marks.
	// Keep large bodies out until the backlog has fallen below both low marks.
	pressure := used+size > omitAtBytes || pending >= omitAtEvents
	if len(e.Ciphertext) > 0 && (pressure || (w.omitLarge && cap(e.Ciphertext) > 4096)) {
		// Decide once, before the first append. Never rewrite an in-flight or
		// retried event whose original digest may already have committed.
		w.omitLarge = true
		omitted = true
		e.Ciphertext = nil
		e.PayloadExpiresAt = time.Time{}
		e.PayloadStoredBytes = 0
		e.PayloadState = PayloadOmittedOverload
		size = eventQueueBytes(e)
	}
	if used+size > relaxQueueBytes {
		w.dropFull("bytes")
		return
	}
	w.pendingBytes.Add(size)
	w.pending.Add(1)
	select {
	case w.ch <- e:
		if omitted {
			w.omitted.Add(1)
		}
		w.pendingTimes = append(w.pendingTimes, e.Time.UnixNano())
	default:
		w.pending.Add(-1)
		w.pendingBytes.Add(-size)
		w.dropFull("events")
	}
}

func (w *Writer) dropFull(limit string) {
	if n := w.dropped.Add(1); w.log != nil && (n == 1 || n%1000 == 0) {
		w.log.Warn("best-effort audit buffer full", "limit", limit, "dropped_total", n)
	}
}

func (w *Writer) Stats() Counters {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := Counters{PayloadsOmitted: w.omitted.Load(), Mode: "best_effort", PendingBytes: w.pendingBytes.Load(), Dropped: w.dropped.Load(), FailedWrites: w.failed.Load(), DeadLetters: w.dead.Load(), Pending: w.pending.Load()}
	// Concurrent producers may enqueue events out of timestamp order.
	if len(w.pendingTimes) > 0 {
		oldest := slices.Min(w.pendingTimes)
		s.OldestPendingAgeSeconds = max(0, time.Since(time.Unix(0, oldest)).Seconds())
	}
	return s
}

func (w *Writer) run(ctx context.Context) {
	defer close(w.done)
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	batch := make([]Event, 0, batchSize)
	var batchBytes int64
	add := func(e Event) {
		batch = append(batch, e)
		batchBytes += eventQueueBytes(e)
	}
	full := func() bool { return len(batch) >= batchSize || batchBytes >= batchTargetBytes }
	markedPermanent := false
	write := w.write
	if write == nil {
		write = func(ctx context.Context, evs []Event) error { return InsertBatch(ctx, w.pool, evs) }
	}
	flush := func(fctx context.Context) error {
		if len(batch) == 0 {
			return nil
		}
		var links []trace.Link
		for _, e := range batch {
			if e.parentSpan.IsSampled() && len(links) < 64 {
				links = append(links, trace.Link{SpanContext: e.parentSpan})
			}
		}
		var span trace.Span
		if len(links) > 0 {
			fctx, span = otel.Tracer("vmcp/audit").Start(fctx, "audit flush", trace.WithNewRoot(), trace.WithLinks(links...))
			defer span.End()
		}
		err := write(fctx, batch)
		if err != nil {
			w.failed.Add(1)
		}
		if err != nil && !isolateEvent(err) {
			return err
		}
		// Keep only unacknowledged entries. The callback visits disjoint groups
		// in order, so compacting the slice cannot overwrite a later group.
		kept := batch[:0]
		var remaining int64
		shared := resolveGroup(fctx, batch, err, write, func(group []Event, result error) {
			if result == nil {
				return
			}
			if isolateEvent(result) {
				if !markedPermanent {
					w.dead.Add(1)
				}
				w.dropped.Add(1)
				w.log.Error("best-effort audit dropping invalid event", "event_id", group[0].EventID, "err", result)
				return
			}
			for _, e := range group {
				remaining += eventQueueBytes(e)
			}
			kept = append(kept, group...)
		})
		w.mu.Lock()
		w.pending.Add(-int64(len(batch) - len(kept)))
		w.pendingBytes.Add(remaining - batchBytes)
		// Isolation can retain a non-contiguous subset of the batch.
		// Keep its timestamps ahead of events queued during the write.
		for i, e := range kept {
			w.pendingTimes[i] = e.Time.UnixNano()
		}
		w.pendingTimes = slices.Delete(w.pendingTimes, len(kept), len(batch))
		clear(batch[len(kept):])
		batch = kept
		batchBytes = remaining
		if len(batch) == 0 {
			markedPermanent = false
		}
		w.mu.Unlock()
		return shared
	}
	// Retain unresolved evidence after shared failures. A subsequent row error
	// must still be isolated even if an earlier attempt failed permanently.
	retry := func(retryCtx context.Context) error {
		delay := 25 * time.Millisecond
		logged := false
		for {
			fctx, cancel := context.WithTimeout(retryCtx, WriteTimeout)
			err := flush(fctx)
			cancel()
			if err == nil {
				if logged {
					w.log.Info("best-effort audit write recovered")
				}
				return nil
			}
			if !logged {
				w.log.Error("best-effort audit write failed; retaining batch", "events", len(batch), "err", err)
				logged = true
			}
			if !markedPermanent && !transient(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				w.dead.Add(int64(len(batch)))
				markedPermanent = true
			}
			select {
			case <-retryCtx.Done():
				return retryCtx.Err()
			case <-time.After(delay):
			}
			delay = min(delay*2, 250*time.Millisecond)
		}
	}
	shutdown := func() {
		w.mu.Lock()
		w.stopped = true
		w.mu.Unlock()
		budget := w.shutdownTimeout
		if budget <= 0 {
			budget = 10 * time.Second
		}
		final, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		for {
			for !full() {
				select {
				case e := <-w.ch:
					add(e)
				default:
					goto flushFinal
				}
			}
		flushFinal:
			if len(batch) == 0 {
				return
			}
			if err := retry(final); err != nil {
				w.mu.Lock()
				lost := w.pending.Swap(0)
				w.pendingBytes.Store(0)
				w.pendingTimes = nil
				w.dropped.Add(lost)
				w.mu.Unlock()
				w.log.Error("best-effort audit shutdown incomplete", "unpersisted_events", lost)
				return
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			shutdown()
			return
		case e := <-w.ch:
			add(e)
			if !full() {
				continue
			}
		case <-t.C:
		}
		if err := retry(ctx); err != nil {
			shutdown()
			return
		}
	}
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// InsertBatch appends the batch in one statement. The journal trigger enables
// synchronous commit. Keep the caller's revision
// (including zero), as in the original per-event Insert path.
func InsertBatch(ctx context.Context, q Sink, evs []Event) error {
	return appendJournal(ctx, q, evs, false)
}
