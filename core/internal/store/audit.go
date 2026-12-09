package store

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/correlation"
)

// AuditEvent is the API read model of an audit row.
type AuditEvent struct {
	// Used only for the independent policy checks and redaction in the API.
	Access authz.AuditPayload `json:"-"`
	correlation.IDs
	Mode                 string  `json:"auditMode"`
	PolicyRevision       int64   `json:"policyRevision"`
	Scope                string  `json:"scope"`
	Boundary             string  `json:"boundary"`
	Direction            string  `json:"direction"`
	ParentOperationID    *string `json:"parentOperationId"`
	PayloadState         string  `json:"payloadState"`
	PayloadOriginalBytes int     `json:"payloadOriginalBytes"`
	PayloadStoredBytes   int     `json:"payloadStoredBytes"`
	PayloadRedactions    int     `json:"payloadRedactions"`

	TenantID      string            `json:"tenantId"`
	EventID       string            `json:"eventId"`
	OperationID   *string           `json:"operationId"`
	RequestID     *string           `json:"requestId"`
	TraceID       string            `json:"traceId"`
	SchemaVersion int               `json:"schemaVersion"`
	ActorType     string            `json:"actorType"`
	ActorID       string            `json:"actorId"`
	Issuer        string            `json:"issuer"`
	Action        string            `json:"action"`
	Target        string            `json:"target"`
	Revision      int64             `json:"configRevision"`
	Stage         string            `json:"stage"`
	ID            int64             `json:"id"`
	Time          time.Time         `json:"time"`
	VirtualServer string            `json:"virtualServer"`
	AgentKey      *string           `json:"agentKey"`
	ClientIP      *string           `json:"clientIp"`
	Method        string            `json:"method"`
	Subject       *string           `json:"subject"`
	Tool          *string           `json:"tool"`
	Upstream      *string           `json:"upstream"`
	Status        string            `json:"status"`
	Reason        *string           `json:"reason"`
	Step          *audit.StepDetail `json:"step,omitempty"`
	DurationMS    int               `json:"durationMs"`
	Redactions    int               `json:"redactions"`
}

// AuditFilter narrows ListAudit. Zero values mean "any".
type AuditFilter struct {
	Upstream, TraceID, EventID, Method                              string
	Offset                                                          int64
	ids                                                             []int64
	ConversationID, RootConversationID, TurnID, ConversationGroupID string
	VirtualServer, AgentKey, Subject, Tool, Status                  string
	Stage, OperationID, RequestID, ActorID                          string
	Activity                                                        string
	Incomplete                                                      bool
	From, To                                                        *time.Time
	BeforeID                                                        int64 // cursor: return events with a smaller id
}

// ListAudit returns events newest first.
func (t *Tx) ListAudit(ctx context.Context, f AuditFilter, limit int) ([]AuditEvent, bool, error) {
	where, args := auditWhere(ctx, f, false)
	q := `SELECT tenant_id,event_id::text,operation_id::text,request_id::text,trace_id,
 schema_version,actor_type,actor_id,issuer,action,target,config_revision,stage,id,ts,
 virtual_server,agent_key,client_ip,method,subject,tool,upstream,status,reason,
 step_detail,duration_ms,redactions,audit_mode,policy_revision,scope,boundary,direction,
 parent_operation_id::text,payload_state,payload_original_bytes,payload_stored_bytes,
 payload_redactions,conversation_id,root_conversation_id,turn_id,conversation_group_id,
 correlation_status,access_class,` + auditDomainsSQL + ` FROM audit_events`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, limit+1)
	q += " ORDER BY id DESC LIMIT $" + strconv.Itoa(len(args))
	if f.Offset > 0 {
		q += " OFFSET " + args.bind(f.Offset)
	}
	rows, err := t.q.Query(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(
			&e.TenantID, &e.EventID, &e.OperationID, &e.RequestID, &e.TraceID,
			&e.SchemaVersion, &e.ActorType, &e.ActorID, &e.Issuer, &e.Action, &e.Target, &e.Revision, &e.Stage, &e.ID, &e.Time,
			&e.VirtualServer, &e.AgentKey, &e.ClientIP, &e.Method, &e.Subject, &e.Tool, &e.Upstream, &e.Status, &e.Reason,
			&e.Step, &e.DurationMS, &e.Redactions, &e.Mode, &e.PolicyRevision, &e.Scope, &e.Boundary, &e.Direction,
			&e.ParentOperationID, &e.PayloadState, &e.PayloadOriginalBytes, &e.PayloadStoredBytes,
			&e.PayloadRedactions, &e.ConversationID, &e.RootConversationID, &e.TurnID, &e.ConversationGroupID,
			&e.CorrelationStatus, &e.Access.Classification, &e.Access.Domains,
		); err != nil {
			return nil, false, err
		}
		e.Access.Tenant = e.TenantID
		e.Access.Direction = e.Direction
		e.Access.CaptureScope = e.Scope
		e.Access.DeniedDiagnostics = e.Scope == "omni_diagnostics"
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// Expose the two disjoint partial indexes to the planner. The lifecycle
// index remains unique. Repeated mutations and standalone facts use the
// smaller non-unique index. Neither branch can match a null operation ID.
const operationEvents = `(
 SELECT event_id,operation_id,parent_operation_id,tenant_id,scope FROM audit_events
 WHERE operation_id IS NOT NULL AND stage IN ('admission','outcome')
 UNION ALL
 SELECT event_id,operation_id,parent_operation_id,tenant_id,scope FROM audit_events
 WHERE operation_id IS NOT NULL AND stage NOT IN ('admission','outcome')
)`

func auditWhere(ctx context.Context, f AuditFilter, grouped bool) ([]string, queryArgs) {
	var args queryArgs
	where := []string{"tenant_id=(SELECT vmcp_tenant_id())"}
	if p, ok := ctx.Value(auditPolicyKey{}).(auditPolicy); ok {
		where = append(where, args.auditPermissionSQL(p, "audit.events.read", "audit_events"))
		if f.ActorID != "" || f.Subject != "" || f.AgentKey != "" {
			where = append(where, args.auditPermissionSQL(p, "audit.identities.read", "audit_events"))
		}
	} else if a, ok := AccessFrom(ctx); ok && a.Role != "admin" {
		where = append(where, `(EXISTS(SELECT 1 FROM virtual_servers v WHERE v.slug=audit_events.virtual_server AND `+args.vsPredicate(ctx, "v")+`) OR actor_id=`+args.bind(a.Actor)+`)`)
	}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	// Classify the whole call by its recorded origin. Upstream attempts inherit
	// membership through an explicit parent operation, never a shared trace ID
	// or virtual-server name (administrative routes can carry those too).
	// Keep parent lookups correlated (OFFSET 0). Otherwise even a ten-row
	// page can build a hash of every matching parent in the journal.
	// A composite HTTP attempt adds one upstream ancestor between the
	// attempt and its origin. Omni can also have an intervening virtual call.
	// All aliases and predicates below are fixed SQL, never filter input.
	ancestor := func(child, alias, predicate string) string {
		return "EXISTS(SELECT 1 FROM " + operationEvents + " " + alias + " WHERE " + alias + ".operation_id=" + child + ".parent_operation_id AND " + alias + ".tenant_id=" + child + ".tenant_id AND (" + predicate + ") OFFSET 0)"
	}
	linked := func(parent, grandparent string) string {
		return ancestor("audit_events", "p", parent+" OR (p.scope='upstream' AND "+ancestor("p", "g", grandparent)+")")
	}
	switch f.Activity {
	case "virtual":
		where = append(where, "(scope='virtual' OR (scope='upstream' AND "+linked("p.scope='virtual'", "g.scope='virtual'")+"))")
	case "control":
		where = append(where, "(scope IN ('control','reads') OR (scope='upstream' AND "+linked("p.scope IN ('control','reads')", "g.scope IN ('control','reads')")+"))")
	case "system":
		where = append(where, "scope='system'")
	case "omni":
		omni := func(alias string) string {
			return alias + ".scope='omni' OR (" + alias + ".scope='virtual' AND " + ancestor(alias, "origin", "origin.scope='omni'") + ")"
		}
		where = append(where, "(scope IN ('omni','omni_diagnostics','omni_embedding','omni_rerank') OR "+linked(omni("p"), omni("g"))+")")
	case "upstream":
		where = append(where, `scope='upstream'`)
	}
	if f.Incomplete {
		outcomeScope := ""
		if p, ok := ctx.Value(auditPolicyKey{}).(auditPolicy); ok {
			outcomeScope = " AND (" + args.auditPermissionSQL(p, "audit.events.read", "o") + ")"
		}
		where = append(where, `stage='admission' AND NOT EXISTS(SELECT 1 FROM audit_events o WHERE o.operation_id=audit_events.operation_id AND o.tenant_id=audit_events.tenant_id AND o.stage='outcome'`+outcomeScope+`)`)
	}
	for column, value := range map[string]string{"conversation_id": f.ConversationID, "root_conversation_id": f.RootConversationID, "turn_id": f.TurnID, "conversation_group_id": f.ConversationGroupID} {
		if value != "" {
			add(column+" = ?", value)
		}
	}
	if f.OperationID != "" {
		where = append(where, `event_id IN (WITH RECURSIVE linked(id) AS (
 SELECT `+args.bind(f.OperationID)+`::uuid
 UNION
 SELECT e.operation_id FROM audit_events e JOIN linked l ON e.parent_operation_id=l.id
 WHERE e.operation_id IS NOT NULL AND e.tenant_id=(SELECT vmcp_tenant_id())
 ) SELECT matched.event_id FROM linked l CROSS JOIN LATERAL (
   SELECT e.event_id FROM `+operationEvents+` e WHERE e.operation_id=l.id OFFSET 0
 ) matched)`)
	}
	for column, value := range map[string]string{"stage": f.Stage, "request_id": f.RequestID, "actor_id": f.ActorID} {
		if value != "" {
			add(column+" = ?", value)
		}
	}
	for column, value := range map[string]string{"upstream": f.Upstream, "trace_id": f.TraceID, "event_id": f.EventID, "method": f.Method} {
		if value != "" {
			add(column+" = ?", value)
		}
	}
	if f.ids != nil {
		add("id = ANY(?::bigint[])", f.ids)
	}
	if f.VirtualServer != "" {
		add("virtual_server = ?", f.VirtualServer)
	}
	if f.AgentKey != "" {
		add("agent_key = ?", f.AgentKey)
	}
	if f.Subject != "" {
		add("subject = ?", f.Subject)
	}
	if f.Tool != "" {
		add("tool = ?", f.Tool)
	}
	if f.Status != "" {
		add("status = ?", f.Status)
	}
	if f.From != nil {
		add("ts >= ?", *f.From)
	}
	if f.To != nil {
		add("ts < ?", *f.To)
	}
	if !grouped && f.BeforeID > 0 {
		add("id < ?", f.BeforeID)
	}

	return where, args
}

// Conversation summaries aggregate authorized, filtered events before pagination.
// Root operation counts exclude linked calls, provider events and diagnostics.
type AuditConversation struct {
	ConversationGroupID string    `json:"conversationGroupId"`
	RootConversationID  string    `json:"rootConversationId"`
	ActorID             string    `json:"actorId,omitempty"`
	FirstTime           time.Time `json:"firstTime"`
	LastTime            time.Time `json:"lastTime"`
	LastID              int64     `json:"lastId"`
	Records             int64     `json:"records"`
	Operations          int64     `json:"operations"`
	Errors              int64     `json:"errors"`
	Conversations       int64     `json:"conversations"`
}

func (t *Tx) ListAuditConversations(ctx context.Context, f AuditFilter, limit int) ([]AuditConversation, bool, error) {
	// Constrain the head lookup to the requested group. The summary is
	// already keyed by that head. Repeating a skewed constant inside the
	// summary can produce an expensive JIT plan for a single group.
	group := f.ConversationGroupID
	f.ConversationGroupID = ""
	where, args := auditWhere(ctx, f, true)
	where = append(where, "conversation_group_id<>''")
	actor := `max(actor_id)`
	// A tenant-wide identity grant covers every already-visible row, including
	// legacy rows which passed the separate metadata and legacy checks.
	if p, ok := ctx.Value(auditPolicyKey{}).(auditPolicy); ok && !p.tenantGrant("audit.identities.read") {
		actor = `CASE WHEN bool_and(` + args.auditPermissionSQL(p, "audit.identities.read", "audit_events") + `) THEN max(actor_id) ELSE '' END`
	}
	summary := ` SELECT conversation_group_id,max(COALESCE(NULLIF(root_conversation_id,''),conversation_id)),
        ` + actor + `,min(ts),max(ts),max(id),count(*),
        count(DISTINCT operation_id) FILTER(WHERE parent_operation_id IS NULL),
        count(DISTINCT operation_id) FILTER(WHERE parent_operation_id IS NULL
          AND stage='outcome' AND status IN ('error','tool_error','denied')),
        count(DISTINCT conversation_id) FILTER(WHERE conversation_id<>'')`
	// Only the newest matching, visible event represents a group. Apply the
	// cursor to those heads, never to the history used for totals or identity
	// redaction. Inline the same visibility predicate at all three lookups.
	// Keep the head comparison outside the lateral lookup (OFFSET 0) so
	// PostgreSQL can memoize the newest ID by group, independent of candidate ID.
	cursor := ""
	if f.BeforeID > 0 {
		cursor = " WHERE candidate.id < " + args.bind(f.BeforeID)
	}
	pageSize := args.bind(limit + 1)
	if f.Offset > 0 {
		pageSize += " OFFSET " + args.bind(f.Offset)
	}
	visible := `WITH visible AS NOT MATERIALIZED (
 SELECT id,event_id,tenant_id,access_class,conversation_group_id,root_conversation_id,
        conversation_id,actor_id,ts,operation_id,parent_operation_id,stage,status
 FROM audit_events WHERE ` + strings.Join(where, " AND ") + `
)`
	heads := `, candidates AS (
 SELECT candidate.conversation_group_id, candidate.id, latest.id AS latest_id
 FROM visible candidate
 CROSS JOIN LATERAL (
   SELECT newest.id FROM visible newest
   WHERE newest.conversation_group_id=candidate.conversation_group_id
   ORDER BY newest.id DESC LIMIT 1
 ) latest
 ` + cursor + `
 ORDER BY candidate.id DESC OFFSET 0
), heads AS (
 -- The candidate itself is visible, so latest_id cannot be smaller.
 -- Testing for no newer ID avoids the very low equality selectivity
 -- estimate that can trigger expensive JIT compilation for small pages.
 SELECT conversation_group_id,id FROM candidates WHERE latest_id <= id
 ORDER BY id DESC LIMIT ` + pageSize + `
)`
	if group != "" {
		// One exact group has at most one head. Find it before applying the
		// cursor so an older event cannot resurrect a previously returned group.
		heads = `, heads AS (SELECT * FROM (
 SELECT conversation_group_id,id FROM visible WHERE conversation_group_id=` + args.bind(group) + ` ORDER BY id DESC LIMIT 1
 ) candidate` + cursor + ` LIMIT ` + pageSize + `)`
	}
	q := visible + heads + `
SELECT summary.* FROM heads CROSS JOIN LATERAL (
` + summary + `
 FROM visible audit_events
 WHERE conversation_group_id=heads.conversation_group_id
 GROUP BY tenant_id,conversation_group_id
) summary ORDER BY heads.id DESC`

	rows, err := t.q.Query(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AuditConversation{}
	for rows.Next() {
		var v AuditConversation
		if err := rows.Scan(&v.ConversationGroupID, &v.RootConversationID, &v.ActorID, &v.FirstTime, &v.LastTime, &v.LastID, &v.Records, &v.Operations, &v.Errors, &v.Conversations); err != nil {
			return nil, false, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}
