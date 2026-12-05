//go:build auditbench

package main

import (
	"bytes"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/testdb"
)

// Use only a disposable local PostgreSQL container. Both database names
// come from testdb.New. No database URL or credentials enter the subprocess.
func TestAuditLogicalRestore(t *testing.T) {
	container := os.Getenv("VMCP_TEST_PG_CONTAINER")
	if container == "" {
		t.Skip("requires disposable PostgreSQL container")
	}
	exerciseAuditRecovery(t, func(t *testing.T, source string) string {
		target := testdb.New(t)
		name := func(raw string) string {
			u, err := url.Parse(raw)
			if err != nil || !strings.HasPrefix(u.Path, "/vmcp_t_") {
				t.Fatal("expected test database")
			}
			return strings.TrimPrefix(u.Path, "/")
		}
		dump := exec.CommandContext(t.Context(), "docker", "exec", container, "pg_dump", "-U", "postgres", "-Fc", "-d", name(source))
		archive, err := dump.Output()
		if err != nil {
			t.Fatal("pg_dump", err)
		}
		defer clear(archive)
		restore := exec.CommandContext(t.Context(), "docker", "exec", "-i", container, "pg_restore", "-U", "postgres", "--exit-on-error", "--single-transaction", "-d", name(target))
		restore.Stdin = bytes.NewReader(archive)
		if out, err := restore.CombinedOutput(); err != nil {
			t.Fatalf("pg_restore: %v %s", err, out)
		}
		return target
	})
}
