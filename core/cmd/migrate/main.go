// migrate is the deployment-only schema migration entry point.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/migrations/v3"
)

func main() {
	if err := run(os.Getenv("VMCP_DATABASE_URL")); err != nil {
		fmt.Fprintln(os.Stderr, logdiag.Error(err))
		os.Exit(1)
	}
}

// Only return operator-safe messages. Driver errors can include connection details.
func run(url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := store.Migrate(ctx, url); err != nil {
		if errors.Is(err, migrations.ErrBaseline) {
			return migrations.ErrBaseline
		}
		if errors.Is(err, migrations.ErrOccupied) {
			return migrations.ErrOccupied
		}
		return fmt.Errorf("database migration failed: %w", err)
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("database connection failed after migration: %w", err)
	}
	defer pool.Close()
	if err := store.BindTenant(ctx, pool); err != nil {
		return fmt.Errorf("tenant database binding failed: %w", err)
	}
	return nil
}
