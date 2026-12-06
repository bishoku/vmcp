package migrations_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/bishoku/vmcp/core/migrations/v3"
	"github.com/jackc/pgx/v5/pgxpool"
)

func database(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	url := testdb.New(t)
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return url, pool
}

func TestRefuseOccupiedDatabaseBeforeWriting(t *testing.T) {
	for name, fixture := range map[string]string{
		"v2": `CREATE TABLE goose_db_version(version_id bigint,is_applied boolean);
 INSERT INTO goose_db_version VALUES(49,true); CREATE TABLE tenants(id uuid)`,
		"partial":             `CREATE TABLE upstreams(id uuid)`,
		"outside search path": `CREATE SCHEMA archived; CREATE TABLE archived.agent_keys(id uuid)`,
		"unrelated":           `CREATE TABLE existing_application(id uuid)`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			url, pool := database(t)
			if _, err := pool.Exec(ctx, fixture); err != nil {
				t.Fatal(err)
			}
			snapshot := func() string {
				var s string
				if err := pool.QueryRow(ctx, `SELECT string_agg(c.oid::text||':'||c.relname,',' ORDER BY c.oid)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema'`).Scan(&s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			before := snapshot()
			for _, err := range []error{store.Migrate(ctx, url), store.CheckSchema(ctx, pool)} {
				if !errors.Is(err, migrations.ErrOccupied) || !strings.Contains(err.Error(), "v2") {
					t.Fatalf("expected actionable refusal, got %v", err)
				}
			}
			sql, err := migrations.FS.ReadFile("00001_v3.sql")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, string(sql)); err == nil || !strings.Contains(err.Error(), "v2") {
				t.Fatalf("direct SQL accepted occupied database: %v", err)
			}
			if after := snapshot(); after != before {
				t.Fatalf("catalog changed: %s -> %s", before, after)
			}
			if name == "v2" {
				var intact bool
				if err := pool.QueryRow(ctx, "SELECT count(*)=1 AND bool_and(version_id=49 AND is_applied) FROM goose_db_version").Scan(&intact); err != nil || !intact {
					t.Fatalf("legacy history changed: %v", err)
				}
			}
		})
	}
}

func TestFailedInstallRollsBackAndCanRetry(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	// Fail after the initial tables have been created.
	if _, err := pool.Exec(ctx, "CREATE FUNCTION bump_config_revision() RETURNS int LANGUAGE sql AS 'SELECT 1'"); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, url); err == nil || errors.Is(err, migrations.ErrOccupied) {
		t.Fatalf("expected DDL conflict, got %v", err)
	}
	var clean bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('vmcp_schema') IS NULL AND to_regclass('tenants') IS NULL").Scan(&clean); err != nil || !clean {
		t.Fatalf("partial install: %v", err)
	}
	if _, err := pool.Exec(ctx, "DROP FUNCTION bump_config_revision()"); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckSchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

func TestRejectUnknownRevisionAndMixedHistory(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"UPDATE vmcp_schema SET version=99999", "UPDATE vmcp_schema SET version=1; CREATE TABLE goose_db_version(version_id bigint)"} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		if store.Migrate(ctx, url) == nil || store.CheckSchema(ctx, pool) == nil {
			t.Fatal("unsafe schema accepted")
		}
	}
}

func TestEarlierDevelopmentBaselineRequiresFreshInstall(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE vmcp_schema(singleton boolean,major int,version int);
 INSERT INTO vmcp_schema VALUES(true,3,1)`); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{store.Migrate(ctx, url), store.CheckSchema(ctx, pool)} {
		if !errors.Is(err, migrations.ErrBaseline) {
			t.Fatal("accepted incompatible development database", err)
		}
	}
}

func TestRejectEarlierDevelopmentBaselines(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE vmcp_schema(singleton boolean,major int,version int,baseline int);
 INSERT INTO vmcp_schema VALUES(true,3,1,2)`); err != nil {
		t.Fatal(err)
	}
	for _, baseline := range []int{2, 3, 4, 5, 6, 7} {
		if _, err := pool.Exec(ctx, "UPDATE vmcp_schema SET baseline=$1", baseline); err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{store.Migrate(ctx, url), store.CheckSchema(ctx, pool)} {
			if !errors.Is(err, migrations.ErrBaseline) {
				t.Fatalf("earlier baseline accepted: %v", err)
			}
		}
		var unchanged bool
		if err := pool.QueryRow(ctx, "SELECT baseline=$1 AND to_regclass('plugin_versions') IS NULL FROM vmcp_schema", baseline).Scan(&unchanged); err != nil || !unchanged {
			t.Fatal("old database changed", err)
		}
	}
}
