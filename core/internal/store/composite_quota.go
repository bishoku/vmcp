package store

import (
	"context"
	"errors"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/jackc/pgx/v5"
)

type CompositeQuota struct {
	Uses       []ProviderUse `json:"uses,omitempty"`
	UpstreamID string        `json:"upstreamId"`
	Revision   int64         `json:"revision"`
	composite.Quota
}

func (t *Tx) CompositeQuota(ctx context.Context, slug string) (CompositeQuota, error) {
	var q CompositeQuota
	err := t.q.QueryRow(ctx, `SELECT id::text,composite_quota_revision,composite_concurrent,composite_per_minute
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
func (t *Tx) SaveCompositeQuota(ctx context.Context, slug, id string, revision int64, limits composite.Quota) (CompositeQuota, error) {
	var zero CompositeQuota
	if !limits.Valid() {
		return zero, invalidPlugin("concurrent must be 1–4096 and perMinute must be 1–1000000")
	}
	current, err := t.CompositeQuota(ctx, slug)
	if err != nil {
		return zero, err
	}
	if current.UpstreamID != id || current.Revision != revision {
		return zero, apierror.PreconditionFailed()
	}
	t.auditTarget("upstream", slug)
	if current.Quota == limits {
		return current, nil
	}
	err = t.q.QueryRow(ctx, `UPDATE upstreams SET composite_concurrent=$2,composite_per_minute=$3,
 composite_quota_revision=composite_quota_revision+1 WHERE id=$1 AND tenant_id=`+tenantSQL+`
 RETURNING composite_quota_revision`, id, limits.Concurrent, limits.PerMinute).Scan(&current.Revision)
	current.Quota = limits
	return current, err
}
