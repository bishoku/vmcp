package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Record is the part of a session that survives the node that opened it.
type Record struct {
	Owner              Owner
	ID                 string
	Slug               string
	KeySlug            string
	Version            string
	LastSeen           time.Time
	Initialized        bool
	ClientCapabilities json.RawMessage
	LoggingLevel       string
}

// SessionStore persists session records so any data-plane node can resume a session.
type SessionStore interface {
	Save(ctx context.Context, r Record) error
	MarkInitialized(ctx context.Context, id string) error
	Load(ctx context.Context, id string) (Record, bool, error)
	Delete(ctx context.Context, id string) error
	Touch(ctx context.Context, id string) error
	// Purge removes records idle for longer than idle.
	Purge(ctx context.Context, idle time.Duration) (int64, error)
}

// PGSessionStore keeps session records in PostgreSQL.
type PGSessionStore struct{ Pool *pgxpool.Pool }

func (s PGSessionStore) Save(ctx context.Context, r Record) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO sessions (id, virtual_server, key_slug, protocol_version, client_capabilities, owner_mode, credential_id, owner_issuer, owner_subject)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (id) DO NOTHING`, r.ID, r.Slug, r.KeySlug, r.Version, r.ClientCapabilities, r.Owner.Mode, r.Owner.CredentialID, r.Owner.Issuer, r.Owner.Subject)
	return err
}

func (s PGSessionStore) Load(ctx context.Context, id string) (Record, bool, error) {
	return scanSession(id, s.Pool.QueryRow(ctx, "SELECT "+sessionFields+" FROM sessions WHERE id=$1 AND terminated_at IS NULL", id), false)
}

const sessionFields = `virtual_server,key_slug,protocol_version,last_seen_at,initialized,client_capabilities,owner_mode,credential_id,owner_issuer,owner_subject,COALESCE(logging_level,'warning')`

var errLeaseLost = errors.New("delivery lease lost")

func scanSession(id string, row pgx.Row, checkLease bool) (Record, bool, error) {
	r := Record{ID: id}
	fields := []any{&r.Slug, &r.KeySlug, &r.Version, &r.LastSeen, &r.Initialized, &r.ClientCapabilities, &r.Owner.Mode, &r.Owner.CredentialID, &r.Owner.Issuer, &r.Owner.Subject, &r.LoggingLevel}
	var live bool
	if checkLease {
		fields = append(fields, &live)
	}
	err := row.Scan(fields...)
	if err == nil && checkLease && !live {
		return Record{}, false, errLeaseLost
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, false, nil
	}
	r.Owner.Principal = r.KeySlug
	return r, err == nil, err
}

func (s PGSessionStore) Delete(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET terminated_at = COALESCE(terminated_at, now()) WHERE id = $1`, id)
	return err
}

func (s PGSessionStore) Touch(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now() WHERE id = $1 AND terminated_at IS NULL`, id)
	return err
}

func (s PGSessionStore) Purge(ctx context.Context, idle time.Duration) (int64, error) {
	// Bound cascading replay/subscription deletes per commit. A concurrent
	// touch is rechecked when the candidate row is locked.
	const page = 200
	var total int64
	var cutoff *time.Time
	for {
		var n int64
		err := s.Pool.QueryRow(ctx, `WITH horizon AS MATERIALIZED (
 SELECT coalesce($1::timestamptz,now()-make_interval(secs=>$2)) AS cutoff
 ), expired AS (
 SELECT id FROM sessions WHERE last_seen_at<(SELECT cutoff FROM horizon)
 OR terminated_at<(SELECT cutoff FROM horizon)
 ORDER BY last_seen_at,id LIMIT $3 FOR UPDATE
 ), removed AS (DELETE FROM sessions s USING expired e WHERE s.id=e.id RETURNING 1)
 SELECT cutoff,(SELECT count(*) FROM removed) FROM horizon`, cutoff, idle.Seconds(), page).Scan(&cutoff, &n)
		if err != nil {
			return total, err
		}
		total += n
		if n < page {
			return total, nil
		}
	}
}

func (s PGSessionStore) MarkInitialized(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE sessions SET initialized = true WHERE id = $1 AND terminated_at IS NULL`, id)
	if err == nil && tag.RowsAffected() != 1 {
		return errors.New("session no longer exists")
	}
	return err
}

// Check ownership on every heartbeat. Only extend a live lease when five
// seconds of its fifteen-second term have elapsed. The UPDATE repeats the
// fence so a delayed worker cannot reclaim an expired or transferred lease.
const streamLease = `WITH renewed AS (
 UPDATE mcp_streams SET lease_until=now()+interval '15 seconds'
 WHERE session_id=$1 AND id=$2 AND owner=$3 AND expires_at>now()
 AND lease_until>now() AND lease_until<=now()+interval '10 seconds' RETURNING 1
), live AS (SELECT FROM renewed UNION ALL SELECT FROM mcp_streams
 WHERE session_id=$1 AND id=$2 AND owner=$3 AND expires_at>now() AND lease_until>now()+interval '10 seconds') `

const subscriptionLease = `WITH renewed AS (
 UPDATE mcp_resource_subscriptions SET lease_until=now()+interval '15 seconds'
 WHERE session_id=$1 AND uri=$2 AND owner=$3 AND expires_at>now() AND NOT failed
 AND lease_until>now() AND lease_until<=now()+interval '10 seconds' RETURNING 1
), live AS (SELECT FROM renewed UNION ALL SELECT FROM mcp_resource_subscriptions
 WHERE session_id=$1 AND uri=$2 AND owner=$3 AND expires_at>now() AND NOT failed AND lease_until>now()+interval '10 seconds') `

func (h *Handler) resolveLease(ctx context.Context, query, sid, key, owner string) (*Session, error) {
	pool := h.Delivery.Pool
	switch store := h.Sessions.Store.(type) {
	case PGSessionStore:
		if store.Pool == pool {
			return h.resolvePGLease(ctx, query, sid, key, owner)
		}
	case *PGSessionStore:
		if store.Pool == pool {
			return h.resolvePGLease(ctx, query, sid, key, owner)
		}
	}
	// Alternate session stores cannot participate in the PostgreSQL statement.
	session, err := h.Sessions.Resolve(ctx, sid)
	if err != nil || session == nil {
		return session, err
	}
	var live bool
	if err := pool.QueryRow(ctx, query+"SELECT EXISTS(SELECT FROM live)", sid, key, owner).Scan(&live); err != nil {
		return nil, err
	}
	if !live {
		return nil, errLeaseLost
	}
	return session, nil
}
func (h *Handler) resolvePGLease(ctx context.Context, query, sid, key, owner string) (*Session, error) {
	row := h.Delivery.Pool.QueryRow(ctx, query+"SELECT "+sessionFields+",EXISTS(SELECT FROM live) FROM sessions WHERE id=$1 AND terminated_at IS NULL", sid, key, owner)
	rec, ok, err := scanSession(sid, row, true)
	return h.Sessions.resolveRecord(sid, rec, ok, err)
}
