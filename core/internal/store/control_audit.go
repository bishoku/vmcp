package store

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/audit"
)

// ControlAuditContext pins server-owned identity before request admission. Slugs
// locate current resources only here, never when authorizing historical payloads.
// Missing targets conservatively remain tenant scoped (including PUT creates).
func (s *Store) ControlAuditContext(ctx context.Context, kind, slug string) (*audit.AccessContext, error) {
	c := &audit.AccessContext{Classification: "tenant", Origin: "control"}
	// One statement pins revision and domain to the same MVCC snapshot.
	// Only these fixed table names are interpolated.
	table := ""
	switch kind {
	case "upstream":
		table = "upstreams"
	case "virtual_server":
		table = "virtual_servers"
	}
	if table == "" {
		if err := s.Pool.QueryRow(ctx, `SELECT vmcp_tenant_id(),revision FROM config_revision`).Scan(&c.Tenant, &c.Revision); err != nil {
			return nil, err
		}
		return c, nil
	}
	d := audit.AccessDomain{Kind: "target", ResourceKind: kind}
	err := s.Pool.QueryRow(ctx, `
 SELECT vmcp_tenant_id(),r.revision,COALESCE(e.resource_id::text,''),COALESCE(e.project_id::text,''),
        COALESCE(e.owner_team_id::text,''),COALESCE(e.epoch_id::text,'')
 FROM config_revision r
 LEFT JOIN `+table+` target ON target.slug=$1 AND target.tenant_id=`+tenantSQL+`
 LEFT JOIN audit_resource_epochs e ON e.resource_kind=$2 AND e.resource_id=target.id
      AND e.end_revision IS NULL AND e.tenant_id=vmcp_tenant_id()`, slug, kind).Scan(&c.Tenant, &c.Revision, &d.ResourceID, &d.ProjectID, &d.OwnerTeamID, &d.EpochID)
	if err != nil {
		return nil, err
	}
	if d.EpochID != "" {
		c.Classification = "resource"
		c.Domains = []audit.AccessDomain{d}
	}
	return c, nil
}

// controlAuditCurrent is also used inside Store.Do after taking the configuration
// revision lock, so a scoped write cannot silently follow an ownership transfer.
func controlAuditCurrent(ctx context.Context, q dbtx, c *audit.AccessContext) (bool, error) {
	if c == nil || c.Origin != "control" || c.Classification != "resource" {
		return true, nil
	}
	if len(c.Domains) != 1 {
		return false, nil
	}
	d := c.Domains[0]
	var current bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM audit_resource_epochs WHERE tenant_id=$1 AND resource_kind=$2 AND resource_id=$3::uuid AND epoch_id=$4::uuid AND end_revision IS NULL)`, c.Tenant, d.ResourceKind, d.ResourceID, d.EpochID).Scan(&current)
	return current, err
}
func (s *Store) ControlAuditCurrent(ctx context.Context, c *audit.AccessContext) (bool, error) {
	return controlAuditCurrent(ctx, s.Pool, c)
}
