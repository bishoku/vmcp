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

func TestInstallRetryAndWrongTenantPreserveEvidence(t *testing.T) {
	ctx := t.Context()
	url := testdb.New(t)
	const tenant = "install-test"
	t.Setenv("VMCP_TENANT_ID", tenant)
	if err := run(url); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var id string
	if err := conn.QueryRow(ctx, `INSERT INTO audit_events(virtual_server,method,status)
 VALUES('','install-probe','ok') RETURNING event_id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var valid bool
		err := conn.QueryRow(ctx, `SELECT vmcp_tenant_id()=$1 AND EXISTS (
 SELECT 1 FROM audit_events WHERE event_id=$2::uuid AND tenant_id=$1
 AND method='install-probe' AND status='ok')`, tenant, id).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("tenant binding or evidence changed: valid=%v err=%v", valid, err)
		}
	}
	check()
	if err := run(url); err != nil {
		t.Fatalf("retry: %v", err)
	}
	check()
	t.Setenv("VMCP_TENANT_ID", "wrong-tenant")
	if err := run(url); err == nil || !strings.Contains(err.Error(), "tenant database binding failed") {
		t.Fatalf("expected tenant refusal, got %v", err)
	}
	check()
}
