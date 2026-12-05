package migrations

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Safe to show even when other database errors may include connection details.
var ErrBaseline = errors.New("incompatible pre-release v3 database. Preserve it and install this build in a separate empty database")

var ErrOccupied = errors.New("vMCP v3 requires a fresh database. It cannot be installed over v2. Create a separate empty database and point VMCP_DATABASE_URL to it. Keep the existing database unchanged")

type reader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Inspect the catalog before creating even a version table. A missing Goose
// ledger is common after partial restores, so its absence cannot establish
// that a database is empty. Look outside search_path as well.
func current(ctx context.Context, q reader) (int, error) {
	var marked, occupied, legacy bool
	err := q.QueryRow(ctx, `SELECT
 coalesce(bool_or(c.relname='vmcp_schema' AND n.nspname=current_schema()),false),
 count(*)>0,
 coalesce(bool_or(c.relname='goose_db_version'),false)
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE c.relkind IN ('r','p','f') AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'`).Scan(&marked, &occupied, &legacy)
	if err != nil {
		return 0, fmt.Errorf("inspect database: %w", err)
	}
	if legacy || occupied && !marked {
		return 0, ErrOccupied
	}
	if !marked {
		return 0, nil
	}
	var major, version, baseline int
	if err := q.QueryRow(ctx, "SELECT major,version,coalesce((to_jsonb(s)->>'baseline')::int,0) FROM vmcp_schema s WHERE singleton").Scan(&major, &version, &baseline); err != nil {
		return 0, fmt.Errorf("invalid vMCP schema marker: %w", err)
	}
	if baseline != 6 {
		return 0, ErrBaseline
	}
	if major != 3 || version < 1 {
		return 0, fmt.Errorf("unsupported vMCP schema %d.%d", major, version)
	}
	return version, nil
}

func files() ([]string, error) {
	names, err := fs.Glob(FS, "*.sql")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("missing v3 baseline")
	}
	for i, name := range names {
		if !strings.HasPrefix(name, fmt.Sprintf("%05d_", i+1)) {
			return nil, fmt.Errorf("unexpected migration %q", name)
		}
	}
	return names, nil
}

func Check(ctx context.Context, q reader) error {
	names, err := files()
	if err != nil {
		return err
	}
	v, err := current(ctx, q)
	if err != nil {
		return err
	}
	if v != len(names) {
		return fmt.Errorf("database schema mismatch: have v3 revision %d, need %d", v, len(names))
	}
	return nil
}

// Apply serializes installers across processes. READ COMMITTED takes a new
// catalog snapshot after acquiring the lock. DDL, seeds and version commit
// together. SQL files must not manage transactions themselves.
func Apply(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	names, err := files()
	if err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(784321901)"); err != nil {
			return err
		}
		v, err := current(ctx, tx)
		if err != nil {
			return err
		}
		if v > len(names) {
			return fmt.Errorf("database v3 revision %d is newer than supported revision %d", v, len(names))
		}
		for i := v; i < len(names); i++ {
			sql, err := FS.ReadFile(names[i])
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("apply %s: %w", names[i], err)
			}
			// The baseline creates and initializes the marker. Later files only
			// describe their schema changes.
			if i > 0 {
				if _, err := tx.Exec(ctx, "UPDATE vmcp_schema SET version=$1 WHERE singleton", i+1); err != nil {
					return err
				}
			}
		}
		return Check(ctx, tx)
	})
}
