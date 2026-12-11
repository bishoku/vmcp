package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/bishoku/vmcp/core/internal/managedcerts"
	"github.com/jackc/pgx/v5"
)

func TestPrepareMixedRecordsAndRetry(t *testing.T) {
	dsn := os.Getenv("VMCP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires test PostgreSQL")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE TEMP TABLE managed_certificates (id text, certificate_pem text, fingerprint_sha256 bytea)"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(nil)
	defer srv.Close()
	c := managedcerts.Describe(srv.Certificate())
	if _, err := conn.Exec(ctx, "INSERT INTO managed_certificates VALUES ('ok',$1,decode($2,'hex')),('corrupt','invalid',decode($2,'hex')),('mismatch',$1,'')", c.PEM, c.Fingerprint); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := materialize(ctx, conn, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, c.Fingerprint+".pem"))
	if err != nil || string(data) != c.PEM {
		t.Fatal("valid record missing", err)
	}
	if _, err := conn.Exec(ctx, "DELETE FROM managed_certificates WHERE id='ok'"); err != nil {
		t.Fatal(err)
	}
	if err := materialize(ctx, conn, dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("stale output after retry", err)
	}
	conn.Close(ctx)
	if err := materialize(ctx, conn, dir); err == nil {
		t.Fatal("database failure unexpectedly succeeded")
	}
}
