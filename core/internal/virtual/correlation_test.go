package virtual

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/agentauth"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/correlation"
	"github.com/bishoku/vmcp/core/internal/omni"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/bishoku/vmcp/core/internal/testidp"
)

func TestBindingCorrelationScope(t *testing.T) {
	mapping := correlation.Config{ConversationID: "/id"}
	snap := &config.Snapshot{Bindings: []config.Binding{{ID: "a", AuditCorrelation: mapping}, {ID: "b", AuditCorrelation: mapping}, {ID: "disabled"}}}
	meta := json.RawMessage(`{"id":"chat"}`)
	owner := Owner{Mode: "oauth", CredentialID: "a", Subject: "first"}
	first := callerCorrelation(snap, owner, meta)
	owner.Subject = "second"
	if first.ConversationGroupID == "" || first != callerCorrelation(snap, owner, meta) {
		t.Fatal("binding should group across subjects")
	}
	owner.CredentialID = "b"
	if other := callerCorrelation(snap, owner, meta); other.ConversationGroupID == "" || other == first {
		t.Fatal("binding scopes must be distinct")
	}
	for _, o := range []Owner{{Mode: "anonymous", CredentialID: "a"}, {Mode: "oauth", CredentialID: "unknown"}, {Mode: "oauth", CredentialID: "disabled"}} {
		if callerCorrelation(snap, o, meta) != (correlation.IDs{}) {
			t.Fatal(o)
		}
	}
}

func TestBindingCorrelationDirectAndOmni(t *testing.T) {
	t.Setenv("VMCP_MCP_20260728", "1")
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	ctx := t.Context()
	db := testdb.New(t)
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Connect(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	r := newRig(t)
	h := r.handler
	defer h.Sessions.Close()
	idp := testidp.New(t)
	h.JWT, err = agentauth.NewVerifier(ctx, agentauth.Config{Issuer: idp.URL(), Audience: "vmcp-gateway"})
	if err != nil {
		t.Fatal(err)
	}
	auth := "Bearer " + idp.Mint(t, testidp.Token{Claims: map[string]any{"scope": "chat"}})
	snap := h.Snap.Snapshot()
	v := snap.VirtualServers["support"]
	v.AuthRequired = true
	v.OmniEnabled = true
	snap.VirtualServers[v.Slug] = v
	snap.AuditTenant = "default"
	snap.Audit = audit.DefaultSettings()
	snap.Audit.Mode = "strict"
	snap.Bindings = []config.Binding{{ID: "binding", Slug: "chat", Conditions: []config.Condition{{Claim: "scope", Op: "contains", Value: "chat"}}, Servers: map[string]bool{"support": true}, AuditCorrelation: correlation.Config{ConversationID: "/client~1conversation"}}}
	box, _ := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	runtimeCtx, cancel := context.WithCancel(ctx)
	recorder := audit.NewRuntime(runtimeCtx, pool, box, h.Log, "strict")
	defer func() { cancel(); <-recorder.Done() }()
	h.Audit = recorder
	meta := map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": map[string]any{}, "client/conversation": "direct-and-omni"}
	resp, m := r.rpcHeaders(t, "support", "", "tools/call", map[string]any{"name": "tables", "arguments": map[string]any{}, "_meta": meta}, http.Header{"Mcp-Protocol-Version": {"2026-07-28"}, "Mcp-Method": {"tools/call"}, "Mcp-Name": {"tables"}, "Authorization": {auth}})
	if m == nil || m.Error != nil {
		t.Fatalf("direct %s %+v", resp.Status, m)
	}
	mux := http.NewServeMux()
	secret := strings.Repeat("s", 32)
	h.RegisterOmni(mux, secret)
	dp := httptest.NewServer(mux)
	defer dp.Close()
	backend, _ := omni.NewBackend(dp.URL, secret)
	gateway := omni.GatewayAudit{Backend: backend}
	op, err := gateway.Begin(ctx, auth, "127.0.0.1", "", omni.AuditStart{Tool: "discover_tools", Payload: json.RawMessage(`{"params":{"_meta":{"client/conversation":"direct-and-omni"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := gateway.Complete(ctx, auth, "127.0.0.1", "", omni.AuditFinish{Ticket: op.Ticket, Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	var scopes, groups int
	err = pool.QueryRow(ctx, `SELECT count(distinct scope),count(distinct conversation_group_id) FROM audit_events WHERE scope IN ('virtual','omni') AND stage='outcome' AND actor_id='binding' AND conversation_id='direct-and-omni' AND conversation_group_id<>''`).Scan(&scopes, &groups)
	if err != nil || scopes != 2 || groups != 1 {
		t.Fatal(scopes, groups, err)
	}
}
