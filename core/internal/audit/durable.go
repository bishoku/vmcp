package audit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"log/slog"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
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

const insertPrefix = `INSERT INTO audit_events
 (event_id,operation_id,request_id,trace_id,schema_version,actor_type,actor_id,issuer,action,target,config_revision,stage,
 ts,virtual_server,agent_key,client_ip,method,subject,tool,upstream,status,reason,duration_ms,redactions,audit_mode,policy_revision,scope,boundary,direction,parent_operation_id,payload_state,payload_original_bytes,payload_stored_bytes,payload_redactions,conversation_id,root_conversation_id,turn_id,conversation_group_id,correlation_status)`

const insertSQL = insertPrefix + `
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30::uuid,$31,$32,$33,$34,$35,$36,$37,$38,$39)
 ON CONFLICT(event_id) DO NOTHING`

func insertArgs(e Event) ([]any, error) {
	e, err := Prepare(e)
	if err != nil {
		return nil, err
	}
	return []any{e.EventID, nullable(e.OperationID), nullable(e.RequestID), e.TraceID, e.SchemaVersion, e.ActorType, e.ActorID, e.Issuer, e.Action, e.Target, e.Revision, e.Stage, e.Time, e.VirtualServer, nullable(e.AgentKey), nullable(e.ClientIP), e.Method, nullable(e.Subject), nullable(e.Tool), nullable(e.Upstream), e.Status, nullable(e.Reason), e.DurationMS, e.Redactions, e.Mode, e.PolicyRevision, e.Scope, e.Boundary, e.Direction, nullable(e.ParentOperationID), e.PayloadState, e.PayloadOriginalBytes, e.PayloadStoredBytes, e.PayloadRedactions, e.ConversationID, e.RootConversationID, e.TurnID, e.ConversationGroupID, e.CorrelationStatus}, nil
}

// Each dependent insert consumes RETURNING from its parent. A replay that
// conflicts on event_id writes neither provenance nor a replacement payload.
const controlEventCTE = `WITH new_event AS (` + insertSQL + ` RETURNING event_id)`
const controlContextInsert = ` INSERT INTO audit_access_contexts(event_id,tenant_id,classification,origin,operation_config_revision,provenance_state)
 SELECT event_id,$40,$41,$42,$43,'verified' FROM new_event`

const controlContextSQL = controlEventCTE + controlContextInsert
const controlDomainSQL = controlEventCTE + `, new_context AS (` + controlContextInsert + ` RETURNING event_id)
 INSERT INTO audit_access_domains(event_id,domain_kind,resource_kind,resource_id,project_id,owner_team_id,epoch_id)
 SELECT event_id,$44,$45,$46,$47,$48,$49 FROM new_context`

func Insert(ctx context.Context, q Sink, e Event) error {
	return insertEvent(ctx, q, e, q.Exec)
}

// The first execution can be pipelined with the transaction durability setting.
func insertEvent(ctx context.Context, q Sink, e Event, firstExec func(context.Context, string, ...any) (pgconn.CommandTag, error)) error {
	e, err := Prepare(e)
	if err != nil {
		return err
	}
	args, err := insertArgs(e)
	if err != nil {
		return err
	}
	query := insertSQL
	c := e.Access
	combined := c != nil && c.Origin == "control" && len(c.Domains) <= 1
	if combined {
		query = controlContextSQL
		args = append(args, c.Tenant, c.Classification, c.Origin, c.Revision)
		if len(c.Domains) == 1 {
			d := c.Domains[0]
			query = controlDomainSQL
			args = append(args, d.Kind, d.ResourceKind, d.ResourceID, nullable(d.ProjectID), nullable(d.OwnerTeamID), d.EpochID)
		}
	}
	tag, err := firstExec(ctx, query, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if !combined {
		if err = insertAccess(ctx, q, e); err != nil {
			return err
		}
	}
	if len(e.Ciphertext) > 0 {
		_, err = q.Exec(ctx, `INSERT INTO audit_payloads(event_id,ciphertext,expires_at) VALUES($1::uuid,$2,$3) ON CONFLICT(event_id) DO NOTHING`, e.EventID, e.Ciphertext, e.PayloadExpiresAt)
	}
	return err
}

// Persist acknowledges local PostgreSQL WAL durability, independent of session defaults.
func Persist(ctx context.Context, pool *pgxpool.Pool, e Event) error {
	if pool == nil {
		return errors.New("audit database pool is nil")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())

	if e.Revision == 0 && e.Access != nil {
		e.Revision = e.Access.Revision
	}
	if e.Revision == 0 {
		if err = tx.QueryRow(ctx, `SELECT revision FROM config_revision`).Scan(&e.Revision); err != nil {
			return err
		}
	}
	durableInsert := func(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
		var tag pgconn.CommandTag
		batch := &pgx.Batch{}
		batch.Queue("SET LOCAL synchronous_commit=on")
		batch.Queue(query, args...).Exec(func(result pgconn.CommandTag) error { tag = result; return nil })
		err := tx.SendBatch(ctx, batch).Close()
		return tag, err
	}
	if err = insertEvent(ctx, tx, e, durableInsert); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func transient(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return strings.HasPrefix(pe.Code, "08") || pe.Code == "40001" || pe.Code == "40P01" || pe.Code == "57P01" || pe.Code == "57P02" || pe.Code == "57P03" || pe.Code == "53300"
	}
	return !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded)
}

// Counters describe process-local failures. Durable incomplete operations are queried separately.
type Counters struct {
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
	parent   trace.SpanContext
	event    Event
	reserved int64
	done     chan error
}

type Durable struct {
	Pool                  *pgxpool.Pool
	Log                   *slog.Logger
	write                 func(context.Context, Event) error
	blocked, failed, dead atomic.Int64
	batchMu               sync.Mutex
	flushing              bool
	pendingBatch          []*persistReq
	queuedBytes           atomic.Int64
}

func NewDurable(pool *pgxpool.Pool, log *slog.Logger) *Durable { return &Durable{Pool: pool, Log: log} }
func (d *Durable) Stats() Counters {
	return Counters{Mode: "strict", PendingBytes: d.queuedBytes.Load(), BlockedAdmissions: d.blocked.Load(), FailedWrites: d.failed.Load(), DeadLetters: d.dead.Load()}
}

func (d *Durable) groupPersist(ctx context.Context, e Event) error {
	if len(batchFromTest(d)) == 0 && d.Pool == nil {
		return Persist(ctx, d.Pool, e)
	}
	size := eventQueueBytes(e)
	if d.queuedBytes.Add(size) > 32<<20 {
		d.queuedBytes.Add(-size)
		return errors.New("strict audit queue capacity exceeded")
	}
	e.RawPayload = nil
	e.Policy = nil
	req := &persistReq{parent: trace.SpanContextFromContext(ctx), event: e, done: make(chan error, 1), reserved: size}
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

func batchFromTest(*Durable) []*persistReq { return nil }

func (d *Durable) flushPendingBatches() {
	for {
		runtime.Gosched()
		d.batchMu.Lock()
		if len(d.pendingBatch) == 0 {
			d.flushing = false
			d.batchMu.Unlock()
			return
		}
		n := min(len(d.pendingBatch), 64)
		batch := make([]*persistReq, n)
		copy(batch, d.pendingBatch[:n])
		d.pendingBatch = d.pendingBatch[n:]
		d.batchMu.Unlock()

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
		err := persistBatch(bctx, d.Pool, batch)
		if span != nil {
			if err != nil {
				span.SetStatus(codes.Error, "database operation failed")
			}
			span.End()
		}
		cancel()
		if err == nil {
			for _, r := range batch {
				d.queuedBytes.Add(-r.reserved)
				r.done <- nil
			}
			continue
		}
		// Fall back to individual persistence so a single bad event cannot fail valid peers.
		for _, r := range batch {
			ictx, icancel := context.WithTimeout(trace.ContextWithSpanContext(context.Background(), r.parent), WriteTimeout)
			persistErr := Persist(ictx, d.Pool, r.event)
			d.queuedBytes.Add(-r.reserved)
			r.done <- persistErr
			icancel()
		}
	}
}

// bulkInsert builds only internally selected INSERT statements. Values remain
// bound parameters, including nullable UUIDs and encrypted payload bytes.
func bulkInsert(prefix string, rows [][]any, suffix string) (string, []any) {
	var query strings.Builder
	query.WriteString(prefix)
	query.WriteString(" VALUES ")
	var args []any
	for i, row := range rows {
		if i > 0 {
			query.WriteByte(',')
		}
		query.WriteByte('(')
		for j, value := range row {
			if j > 0 {
				query.WriteByte(',')
			}
			args = append(args, value)
			fmt.Fprintf(&query, "$%d", len(args))
		}
		query.WriteByte(')')
	}
	query.WriteString(suffix)
	return query.String(), args
}

func persistBatch(ctx context.Context, pool *pgxpool.Pool, batch []*persistReq) error {
	if len(batch) == 0 {
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
		return err
	}
	var fallbackRev int64
	prepared := make([]Event, 0, len(batch))
	eventRows := make([][]any, 0, len(batch))
	seen := make(map[string]bool, len(batch))
	for _, r := range batch {
		e, err := Prepare(r.event)
		if err != nil {
			return err
		}
		if e.Revision == 0 {
			if fallbackRev == 0 {
				if err = tx.QueryRow(ctx, `SELECT revision FROM config_revision`).Scan(&fallbackRev); err != nil {
					return err
				}
			}
			e.Revision = fallbackRev
		}
		args, err := insertArgs(e)
		if err != nil {
			return err
		}
		// Match sequential ON CONFLICT semantics even for duplicate IDs in one batch.
		if seen[e.EventID] {
			continue
		}
		seen[e.EventID] = true
		prepared = append(prepared, e)
		eventRows = append(eventRows, args)
	}
	query, args := bulkInsert(insertPrefix, eventRows, " ON CONFLICT(event_id) DO NOTHING RETURNING event_id::text")
	results, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	inserted := make(map[string]bool, len(prepared))
	for results.Next() {
		var id string
		if err = results.Scan(&id); err != nil {
			results.Close()
			return err
		}
		inserted[id] = true
	}
	err = results.Err()
	results.Close()
	if err != nil {
		return err
	}
	// Dependents are restricted to newly inserted events. Replays cannot backfill
	// ownership onto historical/legacy evidence or replace immutable payloads.
	var contexts, domains, payloads [][]any
	for _, e := range prepared {
		if !inserted[e.EventID] {
			continue
		}
		if c := e.Access; c != nil {
			contexts = append(contexts, []any{e.EventID, c.Tenant, c.Classification, c.Origin, c.Revision, "verified"})
			for _, d := range c.Domains {
				domains = append(domains, []any{e.EventID, d.Kind, d.ResourceKind, d.ResourceID, nullable(d.ProjectID), nullable(d.OwnerTeamID), d.EpochID})
			}
		}
		if len(e.Ciphertext) > 0 {
			payloads = append(payloads, []any{e.EventID, e.Ciphertext, e.PayloadExpiresAt})
		}
	}
	dependents := &pgx.Batch{}
	for _, group := range []struct {
		prefix string
		rows   [][]any
	}{
		{`INSERT INTO audit_access_contexts(event_id,tenant_id,classification,origin,operation_config_revision,provenance_state)`, contexts},
		{`INSERT INTO audit_access_domains(event_id,domain_kind,resource_kind,resource_id,project_id,owner_team_id,epoch_id)`, domains},
		{`INSERT INTO audit_payloads(event_id,ciphertext,expires_at)`, payloads},
	} {
		if len(group.rows) > 0 {
			query, args := bulkInsert(group.prefix, group.rows, "")
			dependents.Queue(query, args...)
		}
	}
	if dependents.Len() > 0 {
		result := tx.SendBatch(ctx, dependents)
		for range dependents.Len() {
			if _, err = result.Exec(); err != nil {
				_ = result.Close()
				return err
			}
		}
		if err = result.Close(); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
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
func (d *Durable) Complete(ctx context.Context, e Event) error {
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

func Pending(ctx context.Context, pool *pgxpool.Pool) (PendingStatus, error) {
	var status PendingStatus
	ctx, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()
	err := pool.QueryRow(ctx, `SELECT count(*),COALESCE(EXTRACT(EPOCH FROM now()-min(a.ts)),0)::float8 FROM audit_events a WHERE a.stage='admission' AND NOT EXISTS(SELECT 1 FROM audit_events o WHERE o.operation_id=a.operation_id AND o.stage='outcome')`).Scan(&status.Incomplete, &status.OldestIncompleteAgeSeconds)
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
	switch mode {
	case "strict":
		return NewDurable(pool, log), nil
	case "best_effort":
		return NewWriter(ctx, pool, log), nil
	default:
		return nil, errors.New("VMCP_AUDIT_MODE must be strict or best_effort")
	}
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
