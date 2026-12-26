// Package delivery persists session-scoped MCP routing and replay independently of nodes.
package delivery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrCapacity = errors.New("MCP delivery capacity or ownership unavailable")

type Store struct {
	Pool     *pgxpool.Pool
	Box      *secrets.Box
	catalog  catalogQueue
	watchMu  sync.Mutex
	watchers map[string]map[string]chan struct{}
}
type Operation struct{ ID, Fence, Stream, Session, StreamOwner string }
type Event struct {
	Seq      int64
	ID       string
	Payload  []byte
	Terminal bool
}

func UUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// A missing session returns no row. Check expiration only on conflict, in
// the original statement snapshot. A live or not-yet-visible competitor must
// never become eligible for retry while we wait for a connection.
const admitOperation = `WITH live AS (
    SELECT id FROM sessions WHERE id=$2 AND terminated_at IS NULL
), admitted AS (
    INSERT INTO mcp_operations(id,session_id,client_request_id,principal_hash,virtual_server,fence,lease_until)
    SELECT $1,id,$3,$4,$5,$6,now()+interval '15 seconds' FROM live
    ON CONFLICT (session_id,client_request_id) WHERE state='running' DO NOTHING
    RETURNING id,session_id,lease_until
), opened AS (
    INSERT INTO mcp_streams(id,session_id,operation_id,owner,lease_until)
    SELECT $7,session_id,id,$8,lease_until FROM admitted RETURNING id
) SELECT CASE
    WHEN EXISTS (SELECT FROM opened) THEN 'opened'
    WHEN EXISTS (SELECT FROM mcp_operations WHERE session_id=$2 AND client_request_id=$3
                 AND state='running' AND lease_until<now()) THEN 'expired'
    ELSE 'busy'
END FROM live`

// Begin admits the operation and claims its initial POST stream atomically.
// The caller must release StreamOwner when the response stream closes.
func (s *Store) Begin(ctx context.Context, session, request, server string, principal []byte) (Operation, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	id := telemetry.RequestID(ctx)
	if id == "" {
		id = UUID()
	}
	op := Operation{ID: id, Fence: UUID(), Stream: UUID(), Session: session, StreamOwner: UUID()}
	if len(request) > 1024 {
		return op, ErrCapacity
	}
	args := []any{op.ID, session, request, principal, server, op.Fence, op.Stream, op.StreamOwner}
	var result string
	if err := s.Pool.QueryRow(ctx, admitOperation, args...).Scan(&result); err != nil {
		return op, ErrCapacity
	}
	switch result {
	case "opened":
		return op, nil
	case "expired":
		// Reclaim and replace in one transaction below.
	default:
		return op, ErrCapacity
	}

	// Purge may already have freed the slot. In either case the unique
	// index still arbitrates concurrent replacements.
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return op, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `UPDATE mcp_operations SET state='abandoned'
        WHERE session_id=$1 AND client_request_id=$2 AND state='running' AND lease_until<now()`, session, request)
	if err != nil {
		return op, err
	}
	if err := tx.QueryRow(ctx, admitOperation, args...).Scan(&result); err != nil || result != "opened" {
		return op, ErrCapacity
	}
	return op, tx.Commit(ctx)
}

func (s *Store) Renew(ctx context.Context, op Operation) (bool, error) {
	var cancelled bool
	err := s.Pool.QueryRow(ctx, `UPDATE mcp_operations SET lease_until=now()+interval '15 seconds' WHERE id=$1 AND fence=$2 AND state='running' AND lease_until>now() RETURNING cancelled`, op.ID, op.Fence).Scan(&cancelled)
	return cancelled, err
}
func (s *Store) Cancel(ctx context.Context, session, request string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE mcp_operations SET cancelled=true WHERE session_id=$1 AND client_request_id=$2 AND state='running'`, session, request)
	return err
}
func (s *Store) Append(ctx context.Context, op Operation, payload []byte, terminal bool) error {
	eventID := UUID()
	sealed, err := s.Box.SealBound(payload, eventID, "mcp.event")
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var count, totalBytes int
	// Lock/fence the operation before accepting an event from a possibly superseded worker.
	if err := tx.QueryRow(ctx, `SELECT bounds.count,bounds.bytes FROM mcp_operations o CROSS JOIN LATERAL (SELECT count(*) AS count,COALESCE(sum(octet_length(payload)),0) AS bytes FROM mcp_events WHERE stream_id=$3) bounds WHERE o.id=$1 AND o.fence=$2 AND o.state='running' AND o.lease_until>now() FOR UPDATE OF o`, op.ID, op.Fence, op.Stream).Scan(&count, &totalBytes); err != nil {
		return err
	}
	if (terminal && count >= 256) || (!terminal && count >= 255) || (!terminal && totalBytes+len(sealed) > 2<<20) || totalBytes+len(sealed) > 12<<20 {
		return ErrCapacity
	}
	if terminal {
		// A terminal event and its completion state remain one atomic durable write.
		tag, err := tx.Exec(ctx, `WITH inserted AS (
            INSERT INTO mcp_events(id,stream_id,payload,terminal) VALUES($1,$2,$3,true) RETURNING id
        ) UPDATE mcp_operations SET state='done' WHERE id=$4 AND fence=$5 AND EXISTS(SELECT 1 FROM inserted)`, eventID, op.Stream, sealed, op.ID, op.Fence)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrCapacity
		}
	} else if _, err := tx.Exec(ctx, `INSERT INTO mcp_events(id,stream_id,payload,terminal) VALUES($1,$2,$3,false)`, eventID, op.Stream, sealed); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.NotifyLocal(op.Session)
	return nil
}
func (s *Store) GetStream(ctx context.Context, session string) (string, error) {
	var id string
	var initial bool
	err := s.Pool.QueryRow(ctx, `INSERT INTO mcp_streams(id,session_id) VALUES($1,$2) ON CONFLICT(session_id) WHERE operation_id IS NULL AND NOT closed DO UPDATE SET expires_at=now()+interval '15 minutes' RETURNING id::text,last_revision=0`, UUID(), session).Scan(&id, &initial)
	if err == nil && initial {
		s.catalog.opened(id)
	}
	return id, err
}
func (s *Store) Resume(ctx context.Context, session, event string) (stream string, seq int64, operation bool, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT e.stream_id::text,e.seq,s.operation_id IS NOT NULL FROM mcp_events e JOIN mcp_streams s ON s.id=e.stream_id WHERE e.id=$1 AND s.session_id=$2 AND s.expires_at>now()`, event, session).Scan(&stream, &seq, &operation)
	return
}
func (s *Store) Claim(ctx context.Context, session, stream, owner string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE mcp_streams SET owner=$3,lease_until=now()+interval '15 seconds' WHERE id=$1 AND session_id=$2 AND expires_at>now() AND (owner=$3 OR lease_until IS NULL OR lease_until<now())`, stream, session, owner)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrCapacity
	}
	return err
}
func (s *Store) Release(ctx context.Context, stream, owner string) {
	_, _ = s.Pool.Exec(ctx, `UPDATE mcp_streams SET owner=NULL,lease_until=NULL WHERE id=$1 AND owner=$2`, stream, owner)
}

const EventPageSize = 32

func (s *Store) Events(ctx context.Context, session, stream, owner string, after int64) ([]Event, error) {
	rows, err := s.Pool.Query(ctx, `SELECT e.seq,e.id::text,e.payload,e.terminal FROM mcp_events e JOIN mcp_streams s ON s.id=e.stream_id WHERE s.id=$1 AND s.session_id=$2 AND s.owner=$3 AND s.lease_until>now() AND s.expires_at>now() AND e.seq>$4 ORDER BY e.seq LIMIT $5`, stream, session, owner, after, EventPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		var sealed []byte
		if err := rows.Scan(&e.Seq, &e.ID, &sealed, &e.Terminal); err != nil {
			return nil, err
		}
		e.Payload, err = s.Box.OpenBound(sealed, e.ID, "mcp.event")
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
func (s *Store) Reply(ctx context.Context, session, id string, response []byte) error {
	sealed, err := s.Box.SealBound(response, id, "mcp.response")
	if err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE mcp_pending_requests p SET response=$3 FROM mcp_operations o WHERE p.id=$1 AND p.session_id=$2 AND p.response IS NULL AND p.expires_at>now() AND o.id=p.operation_id AND o.state='running' AND o.lease_until>now()`, id, session, sealed)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrCapacity
	}
	if err == nil {
		s.NotifyLocal(session)
	}
	return err
}
func (s *Store) Request(ctx context.Context, op Operation, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var count int
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM mcp_pending_requests WHERE operation_id=$1) FROM mcp_operations WHERE id=$1 AND fence=$2 AND state='running' AND lease_until>now() FOR UPDATE`, op.ID, op.Fence).Scan(&count); err != nil {
		return err
	}
	if count >= 32 {
		return ErrCapacity
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mcp_pending_requests(id,operation_id,session_id,expires_at) VALUES($1,$2,$3,now()+interval '60 seconds')`, id, op.ID, op.Session); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) WaitReply(ctx context.Context, op Operation, id string) ([]byte, error) {
	wake, unsubscribe := s.Subscribe(op.Session)
	defer unsubscribe()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = s.Pool.Exec(cleanup, `DELETE FROM mcp_pending_requests WHERE id=$1 AND operation_id=$2`, id, op.ID)
	}()
	for {
		var sealed []byte
		err := s.Pool.QueryRow(ctx, `SELECT response FROM mcp_pending_requests WHERE id=$1 AND operation_id=$2 AND expires_at>now()`, id, op.ID).Scan(&sealed)
		if err != nil {
			return nil, err
		}
		if len(sealed) > 0 {
			return s.Box.OpenBound(sealed, id, "mcp.response")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wake:
		case <-tick.C:
		}
	}
}
func (s *Store) Purge(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `WITH abandoned AS (
 UPDATE mcp_operations SET state='abandoned' WHERE id IN
 (SELECT id FROM mcp_operations WHERE state='running' AND lease_until<now() ORDER BY lease_until LIMIT 200 FOR UPDATE SKIP LOCKED)
 ), expired AS (
 DELETE FROM mcp_streams WHERE id IN
 (SELECT id FROM mcp_streams WHERE expires_at<now() ORDER BY expires_at LIMIT 200 FOR UPDATE SKIP LOCKED)
 ) DELETE FROM mcp_operations WHERE id IN
 (SELECT id FROM mcp_operations WHERE state<>'running' AND created_at<now()-interval '15 minutes' ORDER BY created_at LIMIT 200 FOR UPDATE SKIP LOCKED)`)
	return err
}

func (s *Store) CancelPending(ctx context.Context, op Operation, id string, response []byte) error {
	sealed, err := s.Box.SealBound(response, id, "mcp.response")
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE mcp_pending_requests SET response=$3 WHERE id=$1 AND operation_id=$2 AND response IS NULL`, id, op.ID, sealed)
	if err == nil {
		s.NotifyLocal(op.Session)
	}
	return err
}

// AdmissionMetrics retains deprecated counters at zero for dashboard compatibility.
// Capacity admission no longer accesses PostgreSQL or takes a distributed lock.
func (s *Store) AdmissionMetrics() map[string]float64 {
	return map[string]float64{
		"delivery_admission_lock_seconds_total": 0,
		"delivery_admission_lock_calls_total":   0,
		"delivery_admission_lock_errors_total":  0,
	}
}
