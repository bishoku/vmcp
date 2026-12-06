package store

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CompositeArtifact is used exclusively during background preparation. Fence
// package transfer against changes since the authorized snapshot was built.
func CompositeArtifact(ctx context.Context, pool *pgxpool.Pool, plan composite.Plan) ([]byte, error) {
	t := plan.Ticket
	var raw []byte
	err := pool.QueryRow(ctx, `SELECT a.package FROM composite_bindings b
 JOIN upstreams u ON u.id=b.upstream_id
 JOIN plugin_versions p ON p.id=b.plugin_id AND p.digest=b.digest
 JOIN plugin_artifacts a ON a.tenant_id=p.tenant_id AND a.digest=p.digest
 WHERE u.tenant_id=`+tenantSQL+` AND u.enabled AND u.id=$1 AND u.version=$2
 AND p.id=$3 AND p.digest=decode($4,'hex') AND p.settings_revision=$5
 AND (`+eligiblePlugin+`) AND (SELECT revision FROM config_revision)=$6`, t.Parent, t.ParentVersion, t.PluginID, t.Digest, t.SettingsRevision, plan.Revision).Scan(&raw)
	return raw, err
}
