package store

import (
	"context"
	"errors"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/jackc/pgx/v5"
)

type RESTQuota struct {
	Uses       []ProviderUse `json:"uses,omitempty"`
	UpstreamID string        `json:"upstreamId"`
	Revision   int64         `json:"revision"`
	restapi.Quota
}

func (t *Tx) RESTQuota(ctx context.Context, slug string) (RESTQuota, error) {
	var q RESTQuota
	err := t.q.QueryRow(ctx, `SELECT id::text,rest_quota_revision,rest_concurrent,rest_per_minute
 FROM upstreams WHERE tenant_id=`+tenantSQL+` AND slug=$1 AND kind='rest'`, slug).Scan(&q.UpstreamID, &q.Revision, &q.Concurrent, &q.PerMinute)
	if errors.Is(err, pgx.ErrNoRows) {
		return q, apierror.NotFound("REST upstream", slug)
	}
	if err == nil {
		q.Uses, err = t.providerUses(ctx, q.UpstreamID)
	}
	return q, err
}

// Store.Do serializes configuration writers. A separate revision keeps quota
// changes independent of REST edits and the contract pinned by each consumer.
func (t *Tx) SaveRESTQuota(ctx context.Context, slug, id string, revision int64, limits restapi.Quota) (RESTQuota, error) {
	var zero RESTQuota
	if !limits.Valid() {
		return zero, apierror.Validation([]apierror.FieldError{{Message: "concurrent must be 0–4096 and perMinute must be 0–1000000"}})
	}
	current, err := t.RESTQuota(ctx, slug)
	if err != nil {
		return zero, err
	}
	if current.UpstreamID != id || current.Revision != revision {
		return zero, apierror.PreconditionFailed()
	}
	t.watch(ctx, "upstream", slug)
	t.auditTarget("upstream", slug)
	if current.Quota == limits {
		return current, nil
	}
	err = t.q.QueryRow(ctx, `UPDATE upstreams SET rest_concurrent=$2,rest_per_minute=$3,
 rest_quota_revision=rest_quota_revision+1 WHERE id=$1 AND tenant_id=`+tenantSQL+`
 RETURNING rest_quota_revision`, id, limits.Concurrent, limits.PerMinute).Scan(&current.Revision)
	current.Quota = limits
	return current, err
}
