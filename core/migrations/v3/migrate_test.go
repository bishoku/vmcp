package migrations_test

import (
	"errors"
	"io/fs"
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

func TestUpgradeManagementHistory(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	baseline, err := migrations.FS.ReadFile("00001_v3.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(baseline)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrations.Apply(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM management_changes").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected empty history, count=%d err=%v", count, err)
	}
}

func TestManagementHistoryPages(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	if err := migrations.Apply(ctx, url); err != nil {
		t.Fatal(err)
	}
	s := store.Store{Pool: pool}
	const insert = `INSERT INTO management_changes(actor_key,actor,resource_type,resource_id,resource_name,action,operation_id,changes)
 SELECT $1,'{}','upstream','a','a','update',gen_random_uuid(),'{"enabled":{"old":false,"new":true}}' FROM generate_series(1,$2::int)`
	seed := func(actor string, n int) {
		t.Helper()
		if _, err := pool.Exec(ctx, insert, actor, n); err != nil {
			t.Fatal(err)
		}
	}
	seed("a", 51)
	seed("b", 1)
	f := store.ManagementFilter{ActorKey: "a"}
	p, err := s.ManagementHistory(ctx, f)
	if err != nil || p.Total != 51 || len(p.Items) != 50 || p.Items[0].Changes != nil {
		t.Fatalf("first page count=%d err=%v", p.Total, err)
	}
	seed("a", 1)
	f.Through = p.Through
	f.Offset = 50
	last, err := s.ManagementHistory(ctx, f)
	if err != nil || last.Total != 51 || len(last.Items) != 1 || last.Items[0].ID >= p.Items[49].ID {
		t.Fatalf("last page %+v err=%v", last, err)
	}
	detail, err := s.ManagementDetail(ctx, last.Items[0].ID)
	if err != nil || len(detail.Changes) == 0 {
		t.Fatalf("detail err=%v", err)
	}
}

func TestUpgradeUpstreamPermissions(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	for _, file := range []string{"00001_v3.sql", "00002_management_changes.sql"} {
		raw, err := migrations.FS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := pool.Exec(ctx, `UPDATE vmcp_schema SET version=2;
 INSERT INTO authorization_roles(slug,name) VALUES ('preview-only','Preview'),('old-only','Old'),('copy','Copy'),('execute','Execute');
 INSERT INTO authorization_role_permissions(role_id,permission_id)
 SELECT r.id,p.permission_id FROM authorization_roles r JOIN (VALUES
 ('preview-only','upstreams.rest.preview'),('old-only','upstreams.credentials.update'),
 ('old-only','upstreams.tls.update'),('old-only','upstreams.identity_forwarding.update'),
 ('old-only','upstreams.rest.manage'),('copy','upstreams.connection.update'),('execute','upstreams.rest.execute')
 ) p(slug,permission_id) USING(slug);
 INSERT INTO authorization_assignments(role_id,principal_kind,issuer,principal_id,scope_kind)
 SELECT id,'oidc','https://idp',slug,'tenant' FROM authorization_roles WHERE NOT builtin`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrations.Apply(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := store.LoadAuthorization(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(policy.Assignments) != 4 {
		t.Fatal("lost assignments")
	}
	want := map[string]string{"preview-only": "", "old-only": "", "copy": "upstreams.connection.update", "execute": "upstreams.rest.execute", "upstream-maintainer": "upstreams.catalog.read,upstreams.catalog.refresh,upstreams.read,upstreams.test,upstreams.update"}
	for _, r := range policy.Roles {
		if expected, ok := want[r.Slug]; ok {
			version := int64(2)
			if r.Slug == "upstream-maintainer" {
				version++
			}
			if strings.Join(r.Permissions, ",") != expected || r.Version != version {
				t.Fatalf("unexpected migrated role %+v", r)
			}
			delete(want, r.Slug)
		}
	}
	if len(want) != 0 {
		t.Fatal("missing roles", want)
	}
}

func TestScopeUpgradePreservesMixedAssignments(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	for _, name := range []string{"00001_v3.sql", "00002_management_changes.sql", "00003_upstream_permissions.sql"} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := pool.Exec(ctx, `UPDATE vmcp_schema SET version=3;
 INSERT INTO authorization_roles(slug,name) VALUES ('create-only','Create'),('mixed','Mixed');
 INSERT INTO authorization_role_permissions(role_id,permission_id)
 SELECT id,'upstreams.create' FROM authorization_roles WHERE slug IN ('create-only','mixed');
 INSERT INTO authorization_role_permissions(role_id,permission_id)
 SELECT id,'upstreams.read' FROM authorization_roles WHERE slug='mixed';
 INSERT INTO authorization_assignments(role_id,principal_kind,issuer,principal_id,scope_kind,scope_id)
 SELECT id,'oidc','https://idp',slug,'upstream',gen_random_uuid() FROM authorization_roles WHERE slug IN ('create-only','mixed');
 WITH m AS (INSERT INTO authorization_mappings(issuer,principal_kind,conditions)
 VALUES ('https://idp','oidc','[{"path":"groups","operator":"equals","value":"dev"}]') RETURNING id)
 INSERT INTO authorization_assignments(role_id,mapping_id,scope_kind,scope_id)
 SELECT r.id,m.id,'upstream',gen_random_uuid() FROM authorization_roles r,m WHERE r.slug='create-only'`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrations.Apply(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	var disabled, mixed int
	err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE r.slug='create-only' AND NOT a.enabled AND a.version=2),
 count(*) FILTER(WHERE r.slug='mixed' AND a.enabled AND a.version=1)
 FROM authorization_assignments a JOIN authorization_roles r ON r.id=ANY(a.role_ids)`).Scan(&disabled, &mixed)
	if err != nil || disabled != 2 || mixed != 1 {
		t.Fatalf("disabled=%d mixed=%d err=%v", disabled, mixed, err)
	}
}

func TestTeamManagementUpgrade(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	for _, name := range []string{"00001_v3.sql", "00002_management_changes.sql", "00003_upstream_permissions.sql", "00004_permission_scopes.sql"} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := pool.Exec(ctx, `UPDATE vmcp_schema SET version=4;
 INSERT INTO authorization_roles(slug,name) VALUES ('mapping-only','Mapping'),('mixed','Mixed');
 INSERT INTO authorization_role_permissions(role_id,permission_id)
 SELECT id,'access.mappings.manage' FROM authorization_roles WHERE slug IN ('mapping-only','mixed');
 INSERT INTO authorization_role_permissions(role_id,permission_id)
 SELECT id,'teams.read' FROM authorization_roles WHERE slug='mixed';
 INSERT INTO authorization_assignments(role_id,principal_kind,issuer,principal_id,scope_kind)
 SELECT id,'oidc','https://idp',slug,'tenant' FROM authorization_roles WHERE slug IN ('mapping-only','mixed');
 WITH m AS (INSERT INTO authorization_mappings(issuer,principal_kind,conditions)
 VALUES ('https://idp','oidc','[{"path":"groups","operator":"equals","value":"dev"}]') RETURNING id)
 INSERT INTO authorization_assignments(role_id,mapping_id,scope_kind)
 SELECT r.id,m.id,'tenant' FROM authorization_roles r,m WHERE r.slug='mapping-only'`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrations.Apply(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	var disabled, mixed, remaining, unexpected int
	err = pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE r.slug='mapping-only' AND NOT a.enabled AND a.version=2),
 count(*) FILTER(WHERE r.slug='mixed' AND a.enabled AND a.version=1 AND rp.permission_id='teams.read'),
 (SELECT count(*) FROM authorization_permissions WHERE id LIKE 'access.%'),
 count(*) FILTER(WHERE rp.permission_id IS NOT NULL AND (r.slug='mapping-only' OR rp.permission_id<>'teams.read'))
 FROM authorization_assignments a JOIN authorization_roles r ON r.id=ANY(a.role_ids)
 LEFT JOIN authorization_role_permissions rp ON rp.role_id=r.id
 WHERE r.slug IN ('mapping-only','mixed') AND r.version=2`).Scan(&disabled, &mixed, &remaining, &unexpected)
	if err != nil || disabled != 2 || mixed != 1 || remaining != 0 || unexpected != 0 {
		t.Fatalf("disabled=%d mixed=%d remaining=%d unexpected=%d err=%v", disabled, mixed, remaining, unexpected, err)
	}
}

func TestManagerUpgradePreservesSingleRoleAssignments(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	for _, name := range []string{"00001_v3.sql", "00002_management_changes.sql", "00003_upstream_permissions.sql", "00004_permission_scopes.sql", "00005_team_management.sql"} {
		raw, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := pool.Exec(ctx, `UPDATE vmcp_schema SET version=5;
 INSERT INTO authorization_roles(slug,name) VALUES ('import-only','Import only');
 INSERT INTO authorization_role_permissions(role_id,permission_id) SELECT id,'rest.import' FROM authorization_roles WHERE slug='import-only';
 INSERT INTO authorization_assignments(role_id,principal_kind,issuer,principal_id,scope_kind,capture_scopes,enabled,version)
 SELECT id,'oidc','https://trusted.example','subject','tenant',ARRAY['virtual'],false,7 FROM authorization_roles WHERE slug='import-only'`)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM authorization_assignments a JOIN authorization_roles r ON a.role_ids=ARRAY[r.id]
 WHERE r.slug='import-only' AND NOT r.builtin AND NOT a.enabled AND a.version=7 AND a.capture_scopes=ARRAY['virtual']
 AND NOT EXISTS(SELECT 1 FROM authorization_role_permissions WHERE role_id=r.id))
 AND NOT EXISTS(SELECT 1 FROM authorization_permissions WHERE id='rest.import')`).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatal("legacy assignment or retired permission", err)
	}
}

func TestBackfillOperationEventBudgets(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file >= "00012" {
			break
		}
		sql, err := migrations.FS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = pool.Exec(ctx, `UPDATE vmcp_schema SET version=11;
 INSERT INTO sessions(id,virtual_server,key_slug,protocol_version) VALUES('s','v','','2025-06-18');
 INSERT INTO mcp_operations(id,session_id,client_request_id,principal_hash,virtual_server,fence,lease_until)
 SELECT gen_random_uuid(),'s',req,'hash','v',gen_random_uuid(),now() FROM (VALUES ('empty'),('full')) AS r(req);
 INSERT INTO mcp_streams(id,session_id,operation_id) SELECT gen_random_uuid(),'s',id FROM mcp_operations;
 INSERT INTO mcp_events(id,stream_id,payload)
 SELECT gen_random_uuid(),s.id,decode(bytes,'hex') FROM mcp_streams s
 JOIN mcp_operations o ON o.id=s.operation_id CROSS JOIN (VALUES ('0001'),('020304')) AS p(bytes)
 WHERE o.client_request_id='full'`)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	var valid bool
	err = pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(CASE client_request_id
 WHEN 'full' THEN event_count=2 AND event_bytes=5 ELSE event_count=0 AND event_bytes=0 END)
 FROM mcp_operations`).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("incorrect backfill: %v", err)
	}
}

func TestEditableRolesUpgrade(t *testing.T) {
	ctx := t.Context()
	url, pool := database(t)
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:13] {
		sql, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	_, err = pool.Exec(ctx, `UPDATE vmcp_schema SET version=13;
 INSERT INTO authorization_roles(slug,name,version) VALUES ('custom','Custom',5);
 INSERT INTO authorization_assignments(role_ids,principal_kind,issuer,principal_id,scope_kind,enabled)
 SELECT array_agg(id),'oidc','https://idp','developer','tenant',false FROM authorization_roles WHERE slug IN ('observer','custom');
 CREATE TABLE saved_roles AS SELECT * FROM authorization_roles;
 CREATE TABLE saved_assignments AS SELECT * FROM authorization_assignments;
 CREATE TABLE saved_permissions AS SELECT * FROM authorization_role_permissions;`)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = migrations.Apply(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	var ok bool
	err = pool.QueryRow(ctx, `SELECT
 (SELECT count(*)=11 AND bool_and(NOT r.builtin AND r.version=s.version+s.builtin::int) FROM authorization_roles r JOIN saved_roles s USING(id,slug))
 AND (SELECT jsonb_agg(a ORDER BY id) FROM saved_assignments a)=(SELECT jsonb_agg(a ORDER BY id) FROM authorization_assignments a)
 AND (SELECT jsonb_agg(p ORDER BY role_id,permission_id) FROM saved_permissions p)=(SELECT jsonb_agg(p ORDER BY role_id,permission_id) FROM authorization_role_permissions p)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("roles or assignments changed unexpectedly: %v", err)
	}
}
