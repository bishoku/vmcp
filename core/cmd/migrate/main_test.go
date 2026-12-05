package main

import (
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func TestMigrationRefusalIsActionableAndPrecedesTenantBinding(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `CREATE TABLE tenant_runtime_identity(tenant_id text);
 INSERT INTO tenant_runtime_identity VALUES('default')`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VMCP_TENANT_ID", "replacement")
	err = run(url)
	if err == nil || !strings.Contains(err.Error(), "cannot be installed over v2") || !strings.Contains(err.Error(), "VMCP_DATABASE_URL") {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
	var id string
	if err := conn.QueryRow(ctx, "SELECT tenant_id FROM tenant_runtime_identity").Scan(&id); err != nil || id != "default" {
		t.Fatalf("existing identity changed: %q %v", id, err)
	}
}

func TestMigrationDiagnosticHidesConnectionDetails(t *testing.T) {
	if err := run("postgres://user:private-value@invalid:bad-port/db"); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("unsafe or missing migration error")
	}
}
