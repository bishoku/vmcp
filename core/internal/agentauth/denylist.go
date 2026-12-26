package agentauth

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type denylistSnapshot struct {
	entries  map[[sha256.Size]byte]time.Time
	loadedAt int64
}

// Denylist starts empty. Only a complete read replaces the last successful
// snapshot. A refresh failure never gates startup, readiness or verification.
type Denylist struct {
	latest   atomic.Pointer[denylistSnapshot]
	failures atomic.Uint64
}

func (d *Denylist) Revoked(_ context.Context, hash []byte) (bool, error) {
	if len(hash) != sha256.Size {
		return false, errors.New("invalid JWT digest length")
	}
	s := d.latest.Load()
	if s == nil {
		return false, nil
	}
	expiry, ok := s.entries[[sha256.Size]byte(hash)]
	return ok && time.Now().Before(expiry), nil
}

// Run reads immediately, then once per interval with no concurrent refreshes.
func (d *Denylist) Run(ctx context.Context, pool *pgxpool.Pool, interval time.Duration, log *slog.Logger) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for ctx.Err() == nil {
		d.refresh(ctx, pool, log)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (d *Denylist) refresh(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) {
	start := time.Now()
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := pool.Query(query, `SELECT token_hash, expires_at FROM revoked_jwts WHERE expires_at > now()`)
	next := &denylistSnapshot{entries: make(map[[sha256.Size]byte]time.Time)}
	if err == nil {
		var hash []byte
		var expires time.Time
		_, err = pgx.ForEachRow(rows, []any{&hash, &expires}, func() error {
			if len(hash) != sha256.Size {
				return errors.New("invalid JWT digest length")
			}
			next.entries[[sha256.Size]byte(hash)] = expires
			return nil
		})
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		d.failures.Add(1)
		log.WarnContext(ctx, "JWT denylist refresh failed", "error", logdiag.Error(err), "duration_ms", time.Since(start).Milliseconds(), "initial", d.latest.Load() == nil)
		return
	}
	next.loadedAt = time.Now().Unix()
	d.latest.Store(next)
	log.InfoContext(ctx, "JWT denylist refreshed", "entries", len(next.entries), "duration_ms", time.Since(start).Milliseconds())
}

func (d *Denylist) AppendTo(g map[string]float64) {
	s := d.latest.Load()
	if s == nil {
		s = &denylistSnapshot{}
	}
	g["jwt_denylist_entries"] = float64(len(s.entries))
	g["jwt_denylist_refresh_errors_total"] = float64(d.failures.Load())
	g["jwt_denylist_last_success_timestamp_seconds"] = float64(s.loadedAt)
}
