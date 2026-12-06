package store

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type snapshotReads struct{ count atomic.Int64 }

func (r *snapshotReads) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(d.SQL)), "SELECT") {
		r.count.Add(1)
	}
	return ctx
}
func (*snapshotReads) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Count snapshot SELECTs independently of connection startup and transaction control.
func snapshotReadCount(t *testing.T, pool *pgxpool.Pool, box *secrets.Box) int64 {
	t.Helper()
	cfg := pool.Config()
	reads := &snapshotReads{}
	cfg.ConnConfig.Tracer = reads
	db, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	previous, err := LoadSnapshot(t.Context(), db, box)
	if err != nil {
		t.Fatal(err)
	}
	reads.count.Store(0)
	if _, err = LoadSnapshotWithPrevious(t.Context(), db, box, previous); err != nil {
		t.Fatal(err)
	}
	return reads.count.Load()
}
