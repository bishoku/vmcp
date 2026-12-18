package audit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/secrets"
)

// Publisher returns nil only after the destination has acknowledged acceptance.
// Implementations must bound buffers, respect context cancellation and tolerate duplicates.
type Publisher interface {
	Publish(context.Context, string, []byte) error
	Close()
}

// Exporter delivers at least once using fenced PostgreSQL receipts.
// HTTP fields remain supported for existing callers; broker publishers use Publisher.
type Exporter struct {
	publishLog         logdiag.Dependency
	fillMu             sync.Mutex
	scan               exportScan
	Box                *secrets.Box
	Publisher          Publisher
	Pool               *pgxpool.Pool
	Consumer, Endpoint string
	Client             *http.Client
}

func NewExporter(pool *pgxpool.Pool, consumer, endpoint string) (*Exporter, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`).MatchString(consumer) {
		return nil, errors.New("invalid SIEM consumer or HTTPS endpoint")
	}
	return &Exporter{Pool: pool, Consumer: consumer, Endpoint: endpoint, Client: netpolicy.Client(&http.Client{Timeout: 5 * time.Second})}, nil
}

// NewPublishingExporter shares the HTTP exporter's durable delivery ledger.
func NewPublishingExporter(pool *pgxpool.Pool, consumer string, publisher Publisher) (*Exporter, error) {
	if !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`).MatchString(consumer) || publisher == nil {
		return nil, errors.New("invalid audit consumer or publisher")
	}
	return &Exporter{Pool: pool, Consumer: consumer, Publisher: publisher}, nil
}

// HTTPPublisher preserves the existing HTTPS and egress-policy contract.
type HTTPPublisher struct {
	Endpoint string
	Client   *http.Client
}

func NewHTTPPublisher(endpoint string) (*HTTPPublisher, error) {
	e, err := NewExporter(nil, "validation", endpoint)
	if err != nil {
		return nil, err
	}
	return &HTTPPublisher{e.Endpoint, e.Client}, nil
}
func (p *HTTPPublisher) Close() { p.Client.CloseIdleConnections() }
func (p *HTTPPublisher) Publish(ctx context.Context, id string, raw []byte) error {
	request, err := http.NewRequestWithContext(ctx, "POST", p.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", id)
	response, err := p.Client.Do(request)
	if response != nil {
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	}
	if err != nil {
		return fmt.Errorf("HTTP audit delivery failed: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("HTTP audit destination rejected event (status %d)", response.StatusCode)
	}
	return nil
}

func (e *Exporter) Register(ctx context.Context) error {
	_, err := e.Pool.Exec(ctx, `INSERT INTO audit_export_state(consumer,include_payload) VALUES($1,COALESCE((SELECT (settings->'exportPayloads'->>$1)::boolean FROM audit_settings WHERE singleton),false)) ON CONFLICT(consumer) DO NOTHING`, e.Consumer)
	return err
}

// These positions only schedule work. Receipts remain authoritative. The
// forward page starts near the tip after restart. A second, finite sweep
// revisits older IDs even under continuous writes and out-of-order commits.
type exportScan struct{ head, after, until int64 }

// Probe receipt keys only inside bounded ID windows. LIMIT on the lateral
// lookup prevents a hash anti-join over the consumer's entire delivery ledger.
const missingReceipts = ` i LEFT JOIN LATERAL (
 SELECT true AS found FROM audit_deliveries d WHERE d.consumer=$1 AND d.event_id=i.event_id LIMIT 1
 ) receipt ON true WHERE receipt.found IS NULL ORDER BY i.id LIMIT 250`

const fillSQL = `WITH bounds AS MATERIALIZED (
 SELECT coalesce(max(id),0) AS tip FROM audit_events
), frontier AS MATERIALIZED (
 SELECT coalesce(nullif($2::bigint,0),tip) AS id FROM bounds
), nearby AS MATERIALIZED (
 (SELECT id,event_id FROM audit_events WHERE tenant_id=(SELECT vmcp_tenant_id())
 AND id<=(SELECT id FROM frontier) ORDER BY id DESC LIMIT 250)
 UNION ALL
 (SELECT id,event_id FROM audit_events WHERE tenant_id=(SELECT vmcp_tenant_id())
 AND id>(SELECT id FROM frontier) ORDER BY id LIMIT 250)
), recent AS MATERIALIZED (
 SELECT i.* FROM nearby` + missingReceipts + `
), inspected AS MATERIALIZED (
 SELECT id,event_id FROM audit_events WHERE tenant_id=(SELECT vmcp_tenant_id())
 AND id>$3 AND id<=coalesce(nullif($4::bigint,0),(SELECT tip FROM bounds))
 ORDER BY id LIMIT 4096
), missing AS MATERIALIZED (
 SELECT i.* FROM inspected` + missingReceipts + `
), added AS (
 INSERT INTO audit_deliveries(consumer,event_id)
 SELECT $1,x.event_id FROM (SELECT event_id FROM recent UNION SELECT event_id FROM missing) x
 WHERE EXISTS(SELECT FROM audit_export_state WHERE consumer=$1 AND active)
 ON CONFLICT DO NOTHING RETURNING 1
)
SELECT CASE WHEN (SELECT count(*) FROM recent)=250 THEN (SELECT max(id) FROM recent)
 ELSE coalesce((SELECT max(id) FROM nearby),$2) END,
 CASE WHEN (SELECT count(*) FROM missing)=250 THEN (SELECT max(id) FROM missing)
 WHEN (SELECT count(*) FROM inspected)=4096 THEN (SELECT max(id) FROM inspected) ELSE 0 END,
 coalesce(nullif($4,0),tip),(SELECT count(*) FROM added) FROM bounds
 WHERE EXISTS(SELECT FROM audit_export_state WHERE consumer=$1 AND active)`

func (e *Exporter) Fill(ctx context.Context) error { _, err := e.fill(ctx); return err }

func (e *Exporter) fill(ctx context.Context) (bool, error) {
	e.fillMu.Lock()
	defer e.fillMu.Unlock()
	var next exportScan
	var n int
	err := e.Pool.QueryRow(ctx, fillSQL, e.Consumer, e.scan.head, e.scan.after, e.scan.until).Scan(&next.head, &next.after, &next.until, &n)
	if errors.Is(err, pgx.ErrNoRows) {
		e.scan = exportScan{}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if next.after == 0 || next.after >= next.until {
		next.after = 0
		next.until = 0
	}
	e.scan = next
	return n > 0, nil
}

type exportClaim struct {
	id, tenant string
	attempts   int
	raw, saved []byte
	include    bool
}

// Keep the delivery contract independent of physical layout. New internal
// columns must be explicitly reviewed before they can leave the database.
const exportColumns = `id,ts,virtual_server,agent_key,client_ip,method,
  tool,upstream,status,reason,duration_ms,redactions,
  subject,event_id,operation_id,request_id,trace_id,schema_version,
  actor_type,actor_id,issuer,action,target,config_revision,
  stage,tenant_id,audit_mode,policy_revision,scope,boundary,
  direction,parent_operation_id,payload_state,payload_original_bytes,payload_stored_bytes,payload_redactions,
  conversation_id,root_conversation_id,turn_id,conversation_group_id,correlation_status,access_class,
  access_origin,step_detail`

func (e *Exporter) claimOne(ctx context.Context, lease string) (*exportClaim, error) {
	// Follow the existing (consumer,next_attempt) due index. UUID ordering
	// forced work on the entire equal-time batch before locking one receipt.
	// Check tenant eligibility per candidate and retain the lease fence.
	claim := &exportClaim{}
	err := e.Pool.QueryRow(ctx, `WITH candidate AS (
 SELECT d.consumer,d.event_id FROM audit_deliveries d
 WHERE d.consumer=$1 AND EXISTS(SELECT FROM audit_export_state WHERE consumer=$1 AND active)
 AND (SELECT tenant_id FROM audit_events WHERE event_id=d.event_id)=(SELECT vmcp_tenant_id())
 AND d.next_attempt<=now() AND (d.state='pending' OR (d.state='leased' AND d.lease_until<now()))
 ORDER BY d.next_attempt LIMIT 1 FOR UPDATE OF d SKIP LOCKED), claimed AS (
 UPDATE audit_deliveries d SET state='leased',lease_token=$2,lease_until=now()+interval '30 seconds',attempts=attempts+1
 FROM candidate c WHERE d.consumer=c.consumer AND d.event_id=c.event_id RETURNING d.event_id,d.attempts,d.envelope)
 SELECT c.event_id::text,a.tenant_id,c.attempts,CASE WHEN a.step_detail IS NULL THEN to_jsonb(a)-'step_detail' ELSE to_jsonb(a) END,c.envelope,s.include_payload FROM claimed c JOIN (SELECT `+exportColumns+` FROM audit_events) a ON a.event_id=c.event_id JOIN audit_export_state s ON s.consumer=$1`, e.Consumer, lease).Scan(&claim.id, &claim.tenant, &claim.attempts, &claim.raw, &claim.saved, &claim.include)
	return claim, err
}
func (e *Exporter) Step(ctx context.Context) (bool, error) {
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return false, err
	}
	lease := fmt.Sprintf("%x-%x-%x-%x-%x", token[:4], token[4:6], token[6:8], token[8:10], token[10:])
	claim, err := e.claimOne(ctx, lease)
	if errors.Is(err, pgx.ErrNoRows) {
		if added, fillErr := e.fill(ctx); fillErr != nil || !added {
			return false, fillErr
		}
		claim, err = e.claimOne(ctx, lease)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	id, attempts := claim.id, claim.attempts
	raw, freezeErr := e.freeze(ctx, claim, lease)
	publisher := e.Publisher
	if publisher == nil {
		publisher = &HTTPPublisher{e.Endpoint, e.Client}
	}
	accepted := false
	if freezeErr == nil {
		sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		publishErr := publisher.Publish(sendCtx, id, raw)
		accepted = publishErr == nil
		e.publishLog.Observe(ctx, slog.Default(), slog.LevelWarn, "audit publication", publishErr, "attempt", attempts)
		cancel()
	}
	complete, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if accepted {
		_, err = e.Pool.Exec(complete, `UPDATE audit_deliveries SET state='delivered',delivered_at=now(),lease_until=NULL,envelope=NULL WHERE consumer=$1 AND event_id=$2 AND lease_token=$3`, e.Consumer, id, lease)
	} else {
		state := "pending"
		if attempts >= 20 {
			state = "dead"
		}
		delay := min(3600, 1<<min(attempts, 12))
		_, err = e.Pool.Exec(complete, `UPDATE audit_deliveries SET state=$4,next_attempt=now()+make_interval(secs=>$5),lease_until=NULL WHERE consumer=$1 AND event_id=$2 AND lease_token=$3`, e.Consumer, id, lease, state, delay)
	}
	if err == nil && freezeErr != nil {
		return true, fmt.Errorf("audit export snapshot unavailable: %w", freezeErr)
	}
	return true, err
}

// Stats is safe to expose to restricted operators; no event metadata is included.
func (e *Exporter) Stats(ctx context.Context) ([]byte, error) {
	rows, err := e.Pool.Query(ctx, `SELECT state,count(*) FROM audit_deliveries WHERE consumer=$1 GROUP BY state`, e.Consumer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var state string
		var n int64
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		counts[state] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(counts)
}

// freeze pins the delivery bytes before network I/O. Only the fenced lease owner
// may create a snapshot; retries never rebuild it from changing retention state.
func (e *Exporter) freeze(ctx context.Context, claim *exportClaim, lease string) ([]byte, error) {
	id, saved, include, metadata := claim.id, claim.saved, claim.include, claim.raw

	if len(saved) > 0 {
		if !include {
			return nil, errors.New("payload export authorization revoked")
		}
		if json.Valid(saved) {
			return saved, nil
		}
		if e.Box == nil {
			return nil, errors.New("export snapshot key unavailable")
		}
		return e.Box.OpenBound(saved, e.Consumer+":"+id, "audit.export")
	}
	// Metadata is immutable and protected by its delivery receipt. Avoid extra
	// reads/writes for the existing metadata-only exporter path.
	if !include {
		return metadata, nil
	}
	if e.Box == nil {
		return nil, errors.New("payload export requires an encryption key")
	}
	var event map[string]json.RawMessage
	if json.Unmarshal(metadata, &event) != nil {
		return nil, errors.New("invalid export metadata")
	}
	var state string
	if err := json.Unmarshal(event["payload_state"], &state); err != nil {
		return nil, errors.New("invalid audit payload state")
	}
	var cipher []byte
	var matches bool
	err := e.Pool.QueryRow(ctx, `SELECT tenant_id=$2,CASE WHEN tenant_id=$2 THEN ciphertext END
 FROM audit_payloads WHERE event_id=$1::uuid`, id, claim.tenant).Scan(&matches, &cipher)
	if err == nil && !matches {
		return nil, errors.New("audit payload tenant mismatch")
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var content json.RawMessage
	if len(cipher) > 0 {
		content, err = OpenPayload(e.Box, id, cipher)
		if err != nil {
			return nil, errors.New("audit payload decryption failed")
		}
	} else if state == "captured" || state == "redacted" {
		state = "expired"
	}

	event["payload"], err = json.Marshal(map[string]any{"state": state, "content": content})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	snapshot, err := e.Box.SealBound(raw, e.Consumer+":"+id, "audit.export")
	if err != nil {
		return nil, err
	}
	tag, err := e.Pool.Exec(ctx, `UPDATE audit_deliveries SET envelope=$4 WHERE consumer=$1 AND event_id=$2::uuid AND lease_token=$3::uuid AND state='leased' AND envelope IS NULL
 AND EXISTS (SELECT 1 FROM audit_export_state WHERE consumer=$1 AND active AND include_payload)`, e.Consumer, id, lease, snapshot)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, errors.New("audit export lease or payload permission lost")
	}
	return raw, nil
}
