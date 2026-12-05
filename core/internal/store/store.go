// Package store contains Postgres access shared by both planes.
package store

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bishoku/vmcp/core/migrations/v3"
)

// Connect opens a pgx connection pool and verifies connectivity.
func Connect(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("pool configuration: %w", err)
	}
	return openPool(ctx, cfg)
}
func openPool(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// Migrate applies the independent v3 schema on deployment.
func Migrate(ctx context.Context, databaseURL string) error {
	return migrations.Apply(ctx, databaseURL)
}

// CheckSchema is read-only, including when automatic migration is disabled.
func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := migrations.Check(bounded, pool); err != nil {
		return err
	}
	return CheckTenant(ctx, pool)
}

// TenantID is operator configuration; request headers never select a database.
func TenantID() string {
	id := os.Getenv("VMCP_TENANT_ID")
	if id == "" {
		return "default"
	}
	return id
}
func CheckTenant(ctx context.Context, pool *pgxpool.Pool) error {
	var identity string
	var count int
	if err := pool.QueryRow(ctx, `SELECT tenant_id,(SELECT count(*) FROM tenants) FROM tenant_runtime_identity WHERE singleton`).Scan(&identity, &count); err != nil {
		return fmt.Errorf("tenant identity unavailable")
	}
	if identity != TenantID() || count != 1 {
		return fmt.Errorf("tenant database identity mismatch or shared database")
	}
	return nil
}

// BindTenant initializes a new dedicated deployment. Existing configured
// deployments cannot be reassigned to a different tenant by changing an env var.
func BindTenant(ctx context.Context, pool *pgxpool.Pool) error {
	id := TenantID()
	if !ValidSlug(id) {
		return fmt.Errorf("invalid tenant identity")
	}
	_, err := pool.Exec(ctx, `UPDATE tenant_runtime_identity SET tenant_id=$1 WHERE tenant_id='default' AND NOT EXISTS(SELECT 1 FROM plugin_versions) AND NOT EXISTS(SELECT 1 FROM upstreams) AND NOT EXISTS(SELECT 1 FROM virtual_servers) AND NOT EXISTS(SELECT 1 FROM admin_tokens) AND NOT EXISTS(SELECT 1 FROM agent_keys) AND NOT EXISTS(SELECT 1 FROM audit_events) AND NOT EXISTS(SELECT 1 FROM sessions) AND NOT EXISTS(SELECT 1 FROM browser_sessions)`, id)
	if err != nil {
		return err
	}
	return CheckTenant(ctx, pool)
}
