package store

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DataPools optionally reserves connections for the two journal writers within
// the existing per-process budget. Close both results (Close is idempotent).
func DataPools(ctx context.Context, url string) (*pgxpool.Pool, *pgxpool.Pool, error) {
	cfg, err := poolConfig(url)
	if err != nil {
		return nil, nil, err
	}
	var reserved int
	if raw := os.Getenv("VMCP_DB_AUDIT_CONNS"); raw != "" {
		reserved, err = strconv.Atoi(raw)
		if err != nil || reserved < 0 || reserved > 2 || reserved > int(cfg.MaxConns)-2 {
			return nil, nil, fmt.Errorf("VMCP_DB_AUDIT_CONNS must be 0..2 and leave at least two general connections")
		}
	}
	if reserved == 0 {
		pool, err := openPool(ctx, cfg)
		return pool, pool, err
	}
	journal := cfg.Copy()
	journal.MaxConns = int32(reserved)
	cfg.MaxConns -= journal.MaxConns
	journal.MinConns = min(cfg.MinConns, journal.MaxConns)
	cfg.MinConns -= journal.MinConns
	main, err := openPool(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	writer, err := pgxpool.NewWithConfig(ctx, journal)
	if err != nil {
		main.Close()
		return nil, nil, err
	}
	return main, writer, nil
}
