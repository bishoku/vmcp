package store

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/jackc/pgx/v5"
)

// Both the page and individual inspections use the same historical domains.
// Provider evidence never grants access to a consumer event.
const auditDomainsSQL = `COALESCE((SELECT jsonb_agg(jsonb_build_object(
 'Tenant',audit_events.tenant_id,'Kind',d.resource_kind,'ID',d.resource_id::text,
 'Project',COALESCE(d.project_id::text,''),'OwnerTeam',COALESCE(d.owner_team_id::text,''),
 'Epoch',d.epoch_id::text)) FROM audit_access_domains d
 WHERE d.event_id=audit_events.event_id AND d.domain_kind IN ('consumer','target')),'[]'::jsonb)`

// AuditPayloadAccess reads only immutable metadata/provenance, never ciphertext.
func (s *Store) AuditPayloadAccess(ctx context.Context, id string) (authz.AuditPayload, error) {
	records, err := s.AuditAccessBatch(ctx, []string{id})
	if err != nil {
		return authz.AuditPayload{}, err
	}
	e, ok := records[id]
	if !ok {
		return authz.AuditPayload{}, pgx.ErrNoRows
	}
	return e, nil
}

// AuditAccessBatch loads historical access for explicit event IDs.
func (s *Store) AuditAccessBatch(ctx context.Context, ids []string) (map[string]authz.AuditPayload, error) {
	return auditAccessBatch(ctx, s.Pool, ids)
}

func auditAccessBatch(ctx context.Context, q dbtx, ids []string) (map[string]authz.AuditPayload, error) {
	out := map[string]authz.AuditPayload{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT audit_events.event_id::text,audit_events.tenant_id,audit_events.direction,audit_events.scope,audit_events.access_class,`+auditDomainsSQL+` FROM audit_events WHERE audit_events.event_id=ANY($1::uuid[]) AND audit_events.tenant_id=vmcp_tenant_id()`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var e authz.AuditPayload
		if err = rows.Scan(&id, &e.Tenant, &e.Direction, &e.CaptureScope, &e.Classification, &e.Domains); err != nil {
			return nil, err
		}
		e.DeniedDiagnostics = e.CaptureScope == "omni_diagnostics"
		out[id] = e
	}
	return out, rows.Err()
}
