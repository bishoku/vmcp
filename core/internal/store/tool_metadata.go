package store

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/callercontext"
)

// Never serialize the provider's caller context or a server's configured values.
type MetadataRequirement struct {
	Target string          `json:"target"`
	Fields []MetadataField `json:"fields"`
}
type MetadataField struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

// MetadataRequirements starts from the same enabled tool pairs as ToolCatalog.
// Resolve only the selected composite edges. Ignore stale ownership pins.
func (t *Tx) MetadataRequirements(ctx context.Context, slugs, names []string) ([]MetadataRequirement, error) {
	rows, err := t.q.Query(ctx, `
 SELECT target.slug,target.caller_context FROM upstreams target
 JOIN (
  SELECT DISTINCT edge.id
  FROM unnest($1::text[],$2::text[]) s(slug,name)
  JOIN upstreams u ON u.slug=s.slug AND u.tenant_id=`+tenantSQL+` AND u.enabled
  JOIN upstream_tools ut ON ut.upstream_id=u.id AND ut.name=s.name
  CROSS JOIN LATERAL (`+restTargets+`) edge
  WHERE edge.target_epoch IS NULL OR EXISTS (
   SELECT FROM audit_resource_epochs e WHERE e.epoch_id=edge.target_epoch
   AND e.resource_id=edge.id AND e.resource_kind='upstream' AND e.end_revision IS NULL
   AND e.tenant_id=vmcp_tenant_id() AND (u.owner_team_id IS NULL OR e.owner_team_id=u.owner_team_id))
 ) selected ON selected.id=target.id
 WHERE target.enabled AND target.tenant_id=`+tenantSQL+`
 AND target.caller_context @> '{"enabled":true,"namespaces":[{"metaKey":"vmcp/internal"}]}'
 ORDER BY target.slug`, slugs, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []MetadataRequirement{}
	for rows.Next() {
		var cfg callercontext.Config
		var item MetadataRequirement
		if err = rows.Scan(&item.Target, &cfg); err != nil {
			return nil, err
		}
		for _, field := range cfg.InternalFields() {
			item.Fields = append(item.Fields, MetadataField{Name: field.Name, Required: field.Required})
		}
		if len(item.Fields) > 0 {
			result = append(result, item)
		}
	}
	return result, rows.Err()
}
