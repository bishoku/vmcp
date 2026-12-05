package audit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const insertPrefix = `INSERT INTO audit_events
 (event_id,operation_id,request_id,trace_id,schema_version,actor_type,
  actor_id,issuer,action,target,config_revision,stage,
  ts,virtual_server,agent_key,client_ip,method,subject,
  tool,upstream,status,reason,duration_ms,redactions,
  audit_mode,policy_revision,scope,boundary,direction,parent_operation_id,
  payload_state,payload_original_bytes,payload_stored_bytes,payload_redactions,conversation_id,root_conversation_id,
  turn_id,conversation_group_id,correlation_status,tenant_id,access_class,access_origin,
  step_detail,replay_digest)`

// Distinguish the revision from other numeric fields without coupling
// fallback resolution to its ordinal position in the INSERT.
type journalRevision int64

func eventValues(e Event) []any {
	return []any{
		e.EventID, nullable(e.OperationID), nullable(e.RequestID), e.TraceID, e.SchemaVersion, e.ActorType,
		e.ActorID, e.Issuer, e.Action, e.Target, journalRevision(e.Revision), e.Stage,
		e.Time, e.VirtualServer, nullable(e.AgentKey), nullable(e.ClientIP), e.Method, nullable(e.Subject),
		nullable(e.Tool), nullable(e.Upstream), e.Status, nullable(e.Reason), e.DurationMS, e.Redactions,
		e.Mode, e.PolicyRevision, e.Scope, e.Boundary, e.Direction, nullable(e.ParentOperationID),
		e.PayloadState, e.PayloadOriginalBytes, e.PayloadStoredBytes, e.PayloadRedactions, e.ConversationID, e.RootConversationID,
		e.TurnID, e.ConversationGroupID, e.CorrelationStatus,
	}
}

// Hash only the persisted input. Never serialize Event itself (it also holds
// transient policy and raw input). A reconstructed outcome gets a new clock
// reading on each Complete, so its first recorded timestamp wins. A zero
// revision denotes the original request for a database-resolved revision.
func replayDigest(e Event) ([32]byte, error) {
	e.Time = e.Time.UTC().Truncate(time.Microsecond)
	if e.Stage == "outcome" {
		e.Time = time.Time{}
	}
	var expires time.Time
	if len(e.Ciphertext) > 0 {
		expires = e.PayloadExpiresAt.UTC().Truncate(time.Microsecond)
	}
	fields := []any{"journal-v1", eventValues(e), e.Access, sha256.Sum256(e.Ciphertext), expires}
	if e.Step != nil {
		fields = append(fields, e.Step)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(data), nil
}

// Every append uses one statement. The database forces synchronous commit
// for this transaction. A pool Exec waits for implicit commit. A caller-owned
// transaction (notably configuration mutation) remains responsible for commit.
func Insert(ctx context.Context, q Sink, e Event) error {
	return appendJournal(ctx, q, []Event{e}, false)
}

func Persist(ctx context.Context, pool *pgxpool.Pool, e Event) error {
	if pool == nil {
		return errors.New("audit database pool is nil")
	}
	return appendJournal(ctx, pool, []Event{e}, true)
}

func persistBatch(ctx context.Context, pool *pgxpool.Pool, batch []*persistReq) error {
	events := make([]Event, len(batch))
	for i, r := range batch {
		events[i] = r.event
	}
	return appendJournal(ctx, pool, events, true)
}

// Bind all data. Only fixed SQL fragments and parameter numbers enter the
// statement text. The dependent VALUES tables need explicit types for UUIDs,
// nullable ownership fields and ciphertext.
type journalSQL struct {
	strings.Builder
	args []any
}

func (s *journalSQL) bind(v any) {
	s.args = append(s.args, v)
	s.WriteByte('$')
	s.WriteString(strconv.Itoa(len(s.args)))
}

func (s *journalSQL) dependents(prefix string, rows [][]any, types []string, suffix string) {
	s.WriteString(prefix)
	for i, row := range rows {
		if i > 0 {
			s.WriteByte(',')
		}
		s.WriteByte('(')
		for j, v := range row {
			if j > 0 {
				s.WriteByte(',')
			}
			s.bind(v)
			s.WriteString(types[j])
		}
		s.WriteByte(')')
	}
	s.WriteString(suffix)
}

var errBatchReplayConflict = errors.New("conflicting audit event replay in batch")

func journalStatement(events []Event, resolveRevision bool) (string, []any, error) {
	var s journalSQL
	var domains, payloads [][]any
	seen := make(map[string][32]byte, len(events))
	var candidates strings.Builder
	s.WriteString("WITH fresh AS (")
	s.WriteString(insertPrefix)
	s.WriteString(" VALUES ")
	for _, raw := range events {
		e, err := Prepare(raw)
		if err != nil {
			return "", nil, err
		}
		digest, err := replayDigest(e)
		if err != nil {
			return "", nil, err
		}
		if previous, ok := seen[e.EventID]; ok {
			if previous != digest {
				return "", nil, errBatchReplayConflict
			}
			continue
		}
		if len(seen) > 0 {
			s.WriteByte(',')
			candidates.WriteByte(',')
		}
		seen[e.EventID] = digest
		idParam := len(s.args) + 1
		s.WriteByte('(')
		for i, v := range eventValues(e) {
			if i > 0 {
				s.WriteByte(',')
			}
			if revision, ok := v.(journalRevision); ok {
				if resolveRevision && revision == 0 {
					s.WriteString("(SELECT revision FROM config_revision)")
					continue
				}
				v = int64(revision)
			}
			s.bind(v)
		}
		if c := e.Access; c != nil {
			s.WriteByte(',')
			s.bind(c.Tenant)
			s.WriteByte(',')
			s.bind(c.Classification)
			s.WriteByte(',')
			s.bind(c.Origin)
			for _, d := range c.Domains {
				domains = append(domains, []any{e.EventID, d.Kind, d.ResourceKind, d.ResourceID, nullable(d.ProjectID), nullable(d.OwnerTeamID), d.EpochID})
			}
		} else {
			s.WriteString(",DEFAULT,DEFAULT,DEFAULT")
		}
		s.WriteByte(',')
		if e.Step == nil {
			s.WriteString("NULL")
		} else {
			s.bind(e.Step)
		}
		s.WriteByte(',')
		s.bind(digest[:])
		candidates.WriteString("($" + strconv.Itoa(idParam) + "::uuid,$" + strconv.Itoa(len(s.args)) + "::bytea)")
		s.WriteByte(')')
		if len(e.Ciphertext) > 0 {
			payloads = append(payloads, []any{e.EventID, e.Ciphertext, e.PayloadExpiresAt})
		}
	}
	// Only fresh IDs can acquire children. A retry after independent payload
	// expiry must never restore content or attach new ownership to an old event.
	s.WriteString(" ON CONFLICT(event_id) DO NOTHING RETURNING event_id)")
	if len(domains) > 0 {
		s.dependents(`, linked AS (INSERT INTO audit_access_domains
 (event_id,domain_kind,resource_kind,resource_id,project_id,owner_team_id,epoch_id)
 SELECT d.* FROM (VALUES `, domains, []string{"::uuid", "::text", "::text", "::uuid", "::uuid", "::uuid", "::uuid"}, `) d(event_id,kind,resource_kind,resource_id,project_id,owner_team_id,epoch_id)
 JOIN fresh USING(event_id))`)
	}
	if len(payloads) > 0 {
		s.dependents(`, captured AS (INSERT INTO audit_payloads(event_id,ciphertext,expires_at)
 SELECT p.* FROM (VALUES `, payloads, []string{"::uuid", "::bytea", "::timestamptz"}, `) p(event_id,ciphertext,expires_at)
 JOIN fresh USING(event_id))`)
	}
	// Reuse bound ID and digest parameters. Only duplicates look up existing
	// evidence. A conflict aborts the whole statement, including fresh peers.
	s.WriteString(" SELECT verify_audit_replay(c.id,c.digest) FROM (VALUES ")
	s.WriteString(candidates.String())
	s.WriteString(") c(id,digest) WHERE NOT EXISTS (SELECT FROM fresh f WHERE f.event_id=c.id)")
	return s.String(), s.args, nil
}

func appendJournal(ctx context.Context, q Sink, events []Event, resolveRevision bool) error {
	if len(events) == 0 {
		return nil
	}
	sql, args, err := journalStatement(events, resolveRevision)
	if err != nil {
		return journalInputError{err}
	}
	_, err = q.Exec(ctx, sql, args...)
	return err
}
