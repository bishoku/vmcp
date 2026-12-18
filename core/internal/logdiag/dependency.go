package logdiag

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/jackc/pgx/v5/pgconn"
)

// Dependency tracks one operation. Keep bounded state even when remote
// messages change on every attempt. Report recovery only after a failure.
type Dependency struct {
	mu          sync.Mutex
	since, last time.Time
	suppressed  int
	reason      string
}

func (d *Dependency) Observe(ctx context.Context, log *slog.Logger, level slog.Level, operation string, err error, fields ...any) {
	if log == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if err == nil {
		if !d.since.IsZero() {
			log.InfoContext(ctx, operation+" recovered", "downtime_ms", now.Sub(d.since).Milliseconds(), "suppressed_failures", d.suppressed)
			d.since = time.Time{}
			d.suppressed = 0
		}
		return
	}
	reason, _ := netpolicy.Diagnostic(err)
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		reason = "postgres_" + pg.Code
	} else if reason == "transport_error" {
		reason = "unknown"
	}
	if d.since.IsZero() {
		d.since = now
	} else if reason == d.reason && now.Sub(d.last) < time.Minute {
		d.suppressed++
		return
	}
	d.last, d.reason = now, reason
	args := []any{"error", Error(err), "reason", reason, "suppressed_failures", d.suppressed}
	d.suppressed = 0
	log.Log(ctx, level, operation+" failed", append(args, fields...)...)
}
