package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/testdb"
	legacy "github.com/bishoku/vmcp/core/migrations"
	v3 "github.com/bishoku/vmcp/core/migrations/v3"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Only historical tests use Goose and its process-global configuration.
// Never expose a legacy installer through the deployment path.
var migrationMu sync.Mutex

func migrateV2Fixture(ctx context.Context, url string) error {
	migrationMu.Lock()
	defer migrationMu.Unlock()
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetBaseFS(legacy.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.UpContext(ctx, db, ".")
}

func TestV3RejectsCompleteV2Installation(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := migrateV2Fixture(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, history := range []bool{true, false} {
		if !history {
			if _, err := pool.Exec(ctx, "DROP TABLE goose_db_version"); err != nil {
				t.Fatal(err)
			}
		}
		for _, err := range []error{Migrate(ctx, url), CheckSchema(ctx, pool)} {
			if !errors.Is(err, v3.ErrOccupied) {
				t.Fatalf("history=%v, unexpected error %v", history, err)
			}
		}
		var unchanged bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass('vmcp_schema') IS NULL AND (to_regclass('goose_db_version') IS NOT NULL)=$1", history).Scan(&unchanged); err != nil || !unchanged {
			t.Fatal("changed migration history", err)
		}
	}
}

func TestV3InitialAuthorization(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	p, err := LoadAuthorization(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Assignments) != 0 {
		t.Fatal("unexpected initial grants")
	}
	required := map[string]string{"credential-manager": "virtual_servers.read", "virtual-server-editor": "projects.read", "automation-deployer": "audit.settings.read"}
	operator := false
	for _, role := range p.Roles {
		if role.Slug == "platform-operator" {
			operator = role.Builtin
			for _, permission := range role.Permissions {
				if strings.HasPrefix(permission, "access.") {
					t.Fatal("operator granted access management", permission)
				}
			}
		}
		if permission, ok := required[role.Slug]; ok {
			if !role.Builtin || !slices.Contains(role.Permissions, permission) {
				t.Fatal("missing workflow permission", role.Slug, permission)
			}
			for _, denied := range []string{"audit.payloads.request.read", "audit.payloads.response.read", "ownership.transfer", "config.prune", "access.roles.manage"} {
				if slices.Contains(role.Permissions, denied) {
					t.Fatal("unexpected workflow privilege", role.Slug, denied)
				}
			}
			delete(required, role.Slug)
		}
	}
	if !operator || len(required) != 0 {
		t.Fatal("missing built-in roles", required)
	}
	var identities int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM authorization_mappings)+(SELECT count(*) FROM admin_tokens)").Scan(&identities); err != nil || identities != 0 {
		t.Fatal("unexpected initial identities", identities, err)
	}
}

// Historical migrations must compare the complete original role contents.
// Only project out the retired IDs when exercising the current decision engine.
var retiredAccessPermissions = []string{"access.roles.read", "access.roles.manage", "access.assignments.read", "access.assignments.manage", "access.mappings.read", "access.mappings.manage", "access.evaluate"}
var retiredV2Permissions = []string{"upstreams.credentials.update", "upstreams.tls.update", "upstreams.identity_forwarding.update", "upstreams.rest.manage", "upstreams.rest.preview"}

func currentPermissions(p authz.Policy) authz.Policy {
	p.Roles = slices.Clone(p.Roles)
	for i, r := range p.Roles {
		p.Roles[i].Permissions = slices.DeleteFunc(slices.Clone(r.Permissions), func(id string) bool {
			return id == "rest.import" || slices.Contains(retiredV2Permissions, id) || slices.Contains(retiredAccessPermissions, id)
		})
	}
	return p
}

func legacyPolicy(ctx context.Context, q dbtx) (authz.Policy, error) {
	p, err := readAuthorizationRows(ctx, q, strings.Replace(assignmentSelect, "role_ids::text[]", "ARRAY[role_id::text]", 1))
	if err != nil {
		return authz.Policy{}, err
	}
	return p, currentPermissions(p).Validate()
}
