// Package audit records operations and optional policy-masked payloads.
package audit

import (
	"context"
	"errors"
	"github.com/bishoku/vmcp/core/internal/correlation"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Event is one audited action. Payload is optional and never included in metadata queries.
type Event struct {
	parentSpan trace.SpanContext
	Access     *AccessContext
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
	pool            *pgxpool.Pool
	log             *slog.Logger
	ch              chan Event
	dropped         atomic.Int64
	omitted         atomic.Int64
	omitLarge       bool // protected by mu
	done            chan struct{}
	mu              sync.Mutex
	stopped         bool
	failed          atomic.Int64
	dead            atomic.Int64
	pending         atomic.Int64
	pendingBytes    atomic.Int64
	oldest          atomic.Int64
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
		w.oldest.CompareAndSwap(0, e.Time.UnixNano())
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
	s := Counters{PayloadsOmitted: w.omitted.Load(), Mode: "best_effort", PendingBytes: w.pendingBytes.Load(), Dropped: w.dropped.Load(), FailedWrites: w.failed.Load(), DeadLetters: w.dead.Load(), Pending: w.pending.Load()}
	if oldest := w.oldest.Load(); oldest != 0 {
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
		write = func(ctx context.Context, evs []Event) error { return insert(ctx, w.pool, evs) }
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
			return err
		}
		w.mu.Lock()
		w.pending.Add(-int64(len(batch)))
		w.pendingBytes.Add(-batchBytes)
		clear(batch)
		batch = batch[:0]
		batchBytes = 0
		markedPermanent = false
		if w.pending.Load() == 0 {
			w.oldest.Store(0)
		}
		w.mu.Unlock()
		return nil
	}
	// Once a batch fails, stop draining the bounded queue and retain that exact batch.
	retry := func(retryCtx context.Context) error {
		delay := 25 * time.Millisecond
		logged := false
		for {
			fctx, cancel := context.WithTimeout(retryCtx, WriteTimeout)
			err := flush(fctx)
			cancel()
			if err == nil {
				return nil
			}
			if !logged {
				w.log.Error("best-effort audit write failed; retaining batch", "events", len(batch))
				logged = true
			}
			if !markedPermanent && !transient(err) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				if isolateEvent(err) {
					var kept []Event
					dropped := 0
					for _, e := range batch {
						sctx, scancel := context.WithTimeout(retryCtx, WriteTimeout)
						serr := write(sctx, []Event{e})
						scancel()
						if serr == nil {
							dropped++
							w.pendingBytes.Add(-eventQueueBytes(e))
							continue
						}
						var spe *pgconn.PgError
						if errors.As(serr, &spe) && invalidEventCode(spe.Code) {
							w.dead.Add(1)
							w.dropped.Add(1)
							w.pendingBytes.Add(-eventQueueBytes(e))
							dropped++
							w.log.Error("best-effort audit dropping invalid event", "event_id", e.EventID, "code", spe.Code)
							continue
						}
						kept = append(kept, e)
					}
					if dropped > 0 {
						w.mu.Lock()
						w.pending.Add(-int64(dropped))
						batch = kept
						batchBytes = 0
						for _, e := range kept {
							batchBytes += eventQueueBytes(e)
						}
						if w.pending.Load() == 0 {
							w.oldest.Store(0)
						}
						w.mu.Unlock()
					}
					if len(batch) == 0 {
						return nil
					}
				}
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
				lost := w.pending.Swap(0)
				w.pendingBytes.Store(0)
				w.dropped.Add(lost)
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

// The journal trigger enables synchronous commit. Keep the caller's revision
// (including zero), as in the original per-event Insert path.
func insert(ctx context.Context, q Sink, evs []Event) error {
	return appendJournal(ctx, q, evs, false)
}

func invalidEventCode(code string) bool {
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23")
}

func isolateEvent(err error) bool {
	var pe *pgconn.PgError
	return errors.Is(err, errBatchReplayConflict) || (errors.As(err, &pe) && invalidEventCode(pe.Code))
}

// Purge deletes events older than the retention period and returns how many.
// Payload cleanup must release content first, so metadata deletion cannot
// bypass payload expiry, legal holds or pending payload exports via CASCADE.
func Purge(ctx context.Context, pool *pgxpool.Pool, retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, nil
	}
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tag, err := pool.Exec(bounded, `WITH candidates AS (
 SELECT a.id FROM audit_events a WHERE a.ts < now() - make_interval(secs => $1)
 AND NOT EXISTS(SELECT 1 FROM audit_payloads p WHERE p.event_id=a.event_id)
 AND NOT EXISTS(SELECT 1 FROM audit_legal_holds h JOIN audit_events held ON held.event_id=h.event_id WHERE held.event_id=a.event_id OR (a.operation_id IS NOT NULL AND held.operation_id=a.operation_id) OR (a.request_id IS NOT NULL AND held.request_id=a.request_id))
 AND NOT EXISTS(SELECT 1 FROM audit_export_state consumer WHERE consumer.active AND EXISTS(
  SELECT 1 FROM audit_events sibling WHERE (sibling.event_id=a.event_id OR (a.operation_id IS NOT NULL AND sibling.operation_id=a.operation_id))
  AND NOT EXISTS(SELECT 1 FROM audit_deliveries d WHERE d.consumer=consumer.consumer AND d.event_id=sibling.event_id AND (d.state='delivered' OR (d.state='dead' AND sibling.ts < now() - make_interval(secs => $1 * 2))))))
 AND (a.operation_id IS NULL OR NOT EXISTS(SELECT 1 FROM audit_events p WHERE p.operation_id=a.operation_id AND p.stage='admission')
 OR (EXISTS(SELECT 1 FROM audit_events o WHERE o.operation_id=a.operation_id AND o.stage='outcome')
 AND NOT EXISTS(SELECT 1 FROM audit_events r WHERE r.operation_id=a.operation_id AND r.ts >= now() - make_interval(secs => $1))))
 ORDER BY a.ts,a.id LIMIT 500 FOR UPDATE OF a SKIP LOCKED)
 DELETE FROM audit_events a USING candidates c WHERE a.id=c.id
 AND NOT EXISTS(SELECT 1 FROM audit_events sibling WHERE a.operation_id IS NOT NULL AND sibling.operation_id=a.operation_id AND NOT EXISTS(SELECT 1 FROM candidates selected WHERE selected.id=sibling.id))`, retention.Seconds())
	return tag.RowsAffected(), err
}

// PurgePayloads has an independent lifetime; holds and pending payload exports
// keep evidence available. Metadata remains immutable after content expiry.
func PurgePayloads(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tag, err := pool.Exec(bounded, `WITH candidates AS (
 SELECT p.event_id FROM audit_payloads p JOIN audit_events a USING(event_id)
 WHERE p.expires_at<now()
 AND NOT EXISTS(SELECT 1 FROM audit_legal_holds h JOIN audit_events held ON held.event_id=h.event_id WHERE h.event_id=a.event_id OR (a.operation_id IS NOT NULL AND held.operation_id=a.operation_id) OR (a.request_id IS NOT NULL AND held.request_id=a.request_id))
 AND NOT EXISTS(SELECT 1 FROM audit_export_state s WHERE s.active AND s.include_payload AND NOT EXISTS(SELECT 1 FROM audit_deliveries d WHERE d.consumer=s.consumer AND d.event_id=p.event_id AND (d.state='delivered' OR d.envelope IS NOT NULL)))
 ORDER BY p.expires_at LIMIT 500 FOR UPDATE OF p SKIP LOCKED)
 DELETE FROM audit_payloads p USING candidates c WHERE p.event_id=c.event_id`)
	return tag.RowsAffected(), err
}
