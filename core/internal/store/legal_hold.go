package store

import (
	"context"
	"errors"

	"github.com/bishoku/vmcp/core/internal/apierror"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/jackc/pgx/v5"
)

var ErrAlreadyHeld = errors.New("audit event already on legal hold")

// PlaceLegalHold uses the event's persisted domains, never current ownership.
// Returning an error for duplicates rolls back the no-op without a mutation fact.
func (t *Tx) PlaceLegalHold(ctx context.Context, policy authz.Policy, who authz.Principal, id, reason string) error {
	var revision int64
	if err := t.q.QueryRow(ctx, "SELECT revision FROM authorization_state WHERE singleton FOR SHARE").Scan(&revision); err != nil {
		return err
	}
	if revision != policy.Revision {
		return apierror.PreconditionFailed()
	}
	// Take the INSERT lock before looking up the event. Retention takes SHARE
	// before inspecting holds and cannot purge the event between read and write.
	if _, err := t.q.Exec(ctx, "LOCK TABLE audit_legal_holds IN ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	records, err := auditAccessBatch(ctx, t.q, []string{id})
	if err != nil {
		return err
	}
	event, ok := records[id]
	if !ok || !policy.CanReadAuditPermission(who, event, "audit.legal_hold.manage") {
		return pgx.ErrNoRows
	}
	tag, err := t.q.Exec(ctx, `INSERT INTO audit_legal_holds(event_id,reason) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAlreadyHeld
	}
	return nil
}
