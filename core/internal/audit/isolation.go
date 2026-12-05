package audit

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Input failures occur before any SQL is sent. A bad peer must not prevent the
// other events from committing. Preserve the cause for replay diagnostics.
type journalInputError struct{ error }

func (e journalInputError) Unwrap() error { return e.error }

func isolateEvent(err error) bool {
	var input journalInputError
	if errors.As(err, &input) || errors.Is(err, errBatchReplayConflict) {
		return true
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return false
	}
	if strings.HasPrefix(pe.Code, "22") || strings.HasPrefix(pe.Code, "23") {
		return true
	}
	// Earlier compatible v3 development installs used the default trigger code.
	// Never discard arbitrary trigger failures as malformed events.
	return pe.Code == "P0001" && (pe.Message == "audit context tenant does not match deployment" || pe.Message == "audit domain does not match its recorded epoch and tenant")
}

// Resolve a failed atomic group in input order. Only split row failures. All
// subgroups share the original deadline. A shared failure stops further writes
// and leaves the remaining entries with their original identities for retry.
func resolveGroup[T any](ctx context.Context, group []T, err error, write func(context.Context, []T) error, finish func([]T, error)) error {
	isolated := err != nil && isolateEvent(err)
	if !isolated || len(group) == 1 {
		finish(group, err)
		if !isolated {
			return err
		}
		return nil
	}
	mid := len(group) / 2
	for i, part := range [][]T{group[:mid], group[mid:]} {
		err = ctx.Err()
		if err == nil {
			err = write(ctx, part)
		}
		if shared := resolveGroup(ctx, part, err, write, finish); shared != nil {
			if i == 0 {
				finish(group[mid:], shared)
			}
			return shared
		}
	}
	return nil
}
