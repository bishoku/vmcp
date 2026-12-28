package store

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/callercontext"
)

// A composite can dispatch only to dependencies pinned for the selected tool.
const restTargets = `
 SELECT u.id,u.slug,NULL::uuid AS target_epoch WHERE u.kind='rest'
 UNION
 SELECT dep.id,dep.slug,d.target_epoch FROM composite_dependencies d
 JOIN upstreams dep ON dep.id=d.target_id AND dep.tenant_id=u.tenant_id AND dep.kind='rest'
 WHERE d.upstream_id=u.id AND d.tool=s.name`

func bindMetadata(values callercontext.Metadata, current *vsRow, targets map[string]string) (callercontext.Metadata, error) {
	preserve := values == nil && current != nil
	if preserve {
		values = current.UpstreamMetadata
	}
	result := callercontext.Metadata{}
	for slug, fields := range values {
		id, ok := targets[slug]
		if !ok {
			if preserve {
				continue // Last selection removed.
			}
			return nil, apierror.Validation([]apierror.FieldError{vf("/upstreamMetadata", "select a tool using each configured REST target")})
		}
		if err := callercontext.ValidateValues(fields); err != nil {
			return nil, apierror.Validation([]apierror.FieldError{vf("/upstreamMetadata", err.Error())})
		}
		result[id] = fields
	}
	return result, nil
}

// Check the final state under the configuration revision lock. Apply may change
// a required mapping and supply all of its virtual server values together.
func (t *Tx) CheckVirtualMetadata(ctx context.Context) error {
	if len(t.metadataServers) == 0 && len(t.metadataUpstreams) == 0 {
		return nil
	}
	rows, err := t.q.Query(ctx, `
 SELECT DISTINCT target.caller_context,v.upstream_metadata->target.id::text
 FROM virtual_server_tools vt
 JOIN virtual_servers v ON v.id=vt.virtual_server_id
 JOIN upstreams u ON u.id=vt.upstream_id
 CROSS JOIN LATERAL (SELECT vt.tool_name AS name) s
 CROSS JOIN LATERAL (`+restTargets+`) edge
 JOIN upstreams target ON target.id=edge.id
 WHERE v.tenant_id=`+tenantSQL+` AND v.enabled AND u.enabled AND target.enabled
 AND (v.slug=ANY($1::text[]) OR u.slug=ANY($2::text[]) OR target.slug=ANY($2::text[]))
 AND target.caller_context @> '{"enabled":true,"namespaces":[{"metaKey":"vmcp/internal"}]}'`, t.metadataServers, t.metadataUpstreams)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cfg callercontext.Config
		var values map[string]string
		if err := rows.Scan(&cfg, &values); err != nil {
			return err
		}
		if err := callercontext.ApplyInternal(cfg.InternalFields(), values, nil); err != nil {
			return apierror.Validation([]apierror.FieldError{vf("/upstreamMetadata", err.Error()+" on an enabled virtual server")})
		}
	}
	return rows.Err()
}

// Dependency edits and forced upstream deletion can remove the final path to
// a target without editing its virtual servers. Never revive stale values.
func (t *Tx) pruneMetadata(ctx context.Context) error {
	_, err := t.q.Exec(ctx, `
 WITH removed AS (
 SELECT v.id,array_agg(k.key) keys FROM virtual_servers v
 CROSS JOIN LATERAL jsonb_object_keys(v.upstream_metadata) k(key)
 WHERE v.tenant_id=`+tenantSQL+` AND NOT EXISTS (
 SELECT 1 FROM virtual_server_tools vt JOIN upstreams u ON u.id=vt.upstream_id
 CROSS JOIN LATERAL (SELECT vt.tool_name AS name) s
 CROSS JOIN LATERAL (`+restTargets+`) edge
 WHERE vt.virtual_server_id=v.id AND edge.id=k.key::uuid)
 GROUP BY v.id)
 UPDATE virtual_servers v SET upstream_metadata=v.upstream_metadata-r.keys,
 version=version+1,updated_at=now() FROM removed r WHERE v.id=r.id`)
	return err
}
