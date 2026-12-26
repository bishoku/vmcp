package delivery

import (
	"context"
	"log/slog"
	"time"

	"github.com/bishoku/vmcp/core/internal/logdiag"
)

const cleanupBatch = 1000

// purgeBatch counts the direct mutations independently. Cascaded replay
// deletes do not indicate whether any of the three queues still has work.
func (s *Store) purgeBatch(ctx context.Context) (bool, error) {
	var full bool
	err := s.Pool.QueryRow(ctx, `WITH abandoned AS (
 UPDATE mcp_operations SET state='abandoned' WHERE id IN
 (SELECT id FROM mcp_operations WHERE state='running' AND lease_until<now() ORDER BY lease_until LIMIT $1 FOR UPDATE SKIP LOCKED)
 RETURNING 1
 ), expired AS (
 DELETE FROM mcp_streams WHERE id IN
 -- Leave streams of eligible operations to ON DELETE CASCADE. Taking
 -- their locks independently could pit a replica against another one
 -- deleting the same pairs in the opposite order.
 (SELECT s.id FROM mcp_streams s WHERE s.expires_at<now()
 AND NOT EXISTS (SELECT FROM mcp_operations o WHERE o.id=s.operation_id
                 AND o.state<>'running' AND o.created_at<now()-interval '15 minutes')
 ORDER BY s.expires_at LIMIT $1 FOR UPDATE OF s SKIP LOCKED)
 RETURNING 1
 ), finished AS (
 DELETE FROM mcp_operations WHERE id IN
 (SELECT id FROM mcp_operations WHERE state<>'running' AND created_at<now()-interval '15 minutes' ORDER BY created_at LIMIT $1 FOR UPDATE SKIP LOCKED)
 RETURNING 1
 )
 SELECT greatest((SELECT count(*) FROM abandoned),(SELECT count(*) FROM expired),
                 (SELECT count(*) FROM finished))=$1`, cleanupBatch).Scan(&full)
	return full, err
}

func (s *Store) Purge(ctx context.Context) error {
	_, err := s.purgeBatch(ctx)
	return err
}

// RunCleanup waits a full minute after an empty, partial or failed batch.
// Keep the independent catalog publication loop responsive during a backlog.
func (s *Store) RunCleanup(ctx context.Context) {
	runCleanup(ctx, s.purgeBatch)
}

func runCleanup(ctx context.Context, purge func(context.Context) (bool, error)) {
	var cleanup logdiag.Dependency
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			bounded, cancel := context.WithTimeout(ctx, time.Second)
			full, err := purge(bounded)
			cancel()
			if ctx.Err() != nil {
				return
			}
			cleanup.Observe(ctx, slog.Default(), slog.LevelWarn, "delivery cleanup", err, "retry", true)
			if err == nil && full {
				timer.Reset(100 * time.Millisecond)
			} else {
				timer.Reset(time.Minute)
			}
		}
	}
}
