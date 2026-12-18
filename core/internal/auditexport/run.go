// Package auditexport runs independent, transport-specific audit workers.
package auditexport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/migrations/v3"
)

func Run(ctx context.Context, log *slog.Logger, factory func() (audit.Publisher, error)) error {
	if os.Getenv("VMCP_AUDIT_EXPORT_DATABASE_URL") == "" {
		return errors.New("exporter database URL is required")
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv("VMCP_AUDIT_EXPORT_DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("invalid exporter database configuration: %w", err)
	}
	cfg.MaxConns = 2
	cfg.MinConns = 0
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("exporter database unavailable: %w", err)
	}
	defer pool.Close()
	if err := store.CheckSchema(ctx, pool); err != nil {
		if errors.Is(err, migrations.ErrBaseline) {
			return migrations.ErrBaseline
		}
		if errors.Is(err, migrations.ErrOccupied) {
			return migrations.ErrOccupied
		}
		return fmt.Errorf("exporter database schema or tenant identity mismatch: %w", err)
	}
	publisher, err := factory()
	if err != nil {
		return fmt.Errorf("invalid audit publisher configuration: %w", err)
	}
	defer publisher.Close()
	exporter, err := audit.NewPublishingExporter(pool, os.Getenv("VMCP_AUDIT_EXPORT_CONSUMER"), publisher)
	if err != nil {
		return err
	}
	if key := os.Getenv("VMCP_MASTER_KEY"); key != "" {
		exporter.Box, err = secrets.FromEnv(key)
		if err != nil {
			return fmt.Errorf("invalid audit encryption configuration: %w", err)
		}
	}
	if err := exporter.Register(ctx); err != nil {
		return fmt.Errorf("exporter registration failed: %w", err)
	}
	metrics := &exportMetrics{}
	stopMetrics, err := startMetrics(metrics)
	if err != nil {
		return err
	}
	defer stopMetrics()
	initial, initialCancel := context.WithTimeout(ctx, 5*time.Second)
	if os.Getenv("VMCP_AUDIT_EXPORT_METRICS_ADDR") != "" {
		metrics.collect(initial, exporter)
	}
	initialCancel()
	var steps, statsLog logdiag.Dependency
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	stats := time.NewTicker(time.Minute)
	defer stats.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-stats.C:
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			var counts []byte
			var err error
			if os.Getenv("VMCP_AUDIT_EXPORT_METRICS_ADDR") != "" {
				counts, err = metrics.collect(bounded, exporter)
			} else {
				counts, err = exporter.Stats(bounded)
			}
			cancel()
			statsLog.Observe(ctx, log, slog.LevelWarn, "audit delivery statistics", err)
			if err == nil {
				log.Info("audit delivery counts", "counts", string(counts))
			}
		case <-tick.C:
			for i := 0; i < 500; i++ {
				bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
				more, err := exporter.Step(bounded)
				cancel()
				steps.Observe(ctx, log, slog.LevelError, "audit export attempt", err)
				if err != nil {
					break
				}
				if !more {
					break
				}
			}
		}
	}
}
