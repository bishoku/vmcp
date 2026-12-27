package e2e

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/controlplane"
	"github.com/bishoku/vmcp/core/internal/store"
)

func TestManagementMCPSDK(t *testing.T) {
	if os.Getenv("VMCP_REQUIRE_SDK_INTEROP") != "1" {
		return
	}
	e := setup(t)
	db := &store.Store{Pool: e.pool, Box: e.syncer.Box}
	var token string
	err := db.Do(e.ctx, func(tx *store.Tx) error {
		_, key, err := tx.CreateAdminToken(e.ctx, "interop", store.AdminTokenInput{Scope: "admin"})
		if err != nil {
			return err
		}
		token = key
		return tx.SetMCPSettings(e.ctx, store.MCPSettings{Version: 1, Grants: map[string][]string{"platform-administrator": {"search", "inspect", "diagnose"}}})
	})
	if err != nil {
		t.Fatal(err)
	}
	cp := &controlplane.Server{ManagementMCP: true, Store: db, Log: slog.Default()}
	defer cp.CloseAudit()
	server := httptest.NewServer(cp.Handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../../web/scripts/management-mcp.mjs", server.URL+"/api/v1/mcp")
	cmd.Env = append(os.Environ(), "VMCP_INTEROP_KEY="+token)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}
