package virtual

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/pii"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestSinglePublication(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8,::1/128")
	for _, tc := range []string{"ok", "strict", "relax", "capture", "no grant", "other digest", "other server", "old snapshot", "other tenant", "wrong name", "no policy", "write", "post", "protected", "bad response", "audit failure", "revoked"} {
		t.Run(tc, func(t *testing.T) {
			var calls, results atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != "/account" {
					t.Error("unexpected request")
				}
				if tc == "bad response" {
					io.WriteString(w, "invalid")
					return
				}
				io.WriteString(w, `{"public":"secret123","private":"never"}`)
			}))
			defer srv.Close()
			op := restapi.Operation{Name: "lookup", Enabled: true, Method: "GET", Path: "/account", ReadOnly: tc != "write", ResponseSchema: json.RawMessage(`{"type":"object","properties":{"public":{"type":"string"},"private":{"type":"string"}}}`), ResponseFieldPaths: [][]string{{"public"}}}
			if tc == "post" {
				op.Method = "POST"
				op.ReadOnly = false
			}
			compiled, err := restapi.Compile(srv.URL, restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{op}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := newRig(t)
			h := r.handler
			s := h.Snap.(staticSnap).s
			provider := &checkedSnapshot{}
			provider.snap.Store(s)
			h.Snap = provider
			s.Upstreams["p"] = config.Upstream{ID: "p", Slug: "summary", Tenant: "tenant", Kind: "composite_rest"}
			child := config.Upstream{ID: "c", Slug: "accounts", Tenant: "tenant", Kind: "rest", REST: compiled, URL: srv.URL}
			if tc == "other tenant" {
				child.Tenant = "other"
			}
			s.Upstreams["c"] = child
			mask, err := pii.Compile(pii.Config{Enabled: true, CustomRules: []pii.Rule{{Name: "secret", Pattern: "secret[0-9]+"}}})
			if err != nil {
				t.Fatal(err)
			}
			s.VirtualServers["support"] = config.VirtualServer{Slug: "support", PII: mask, Tools: []config.VirtualTool{{UpstreamID: "p", UpstreamName: "overview", Tool: mcp.Tool{Name: "summary", InputSchema: json.RawMessage(`{"type":"object"}`)}}}}
			ro := true
			rule := invocation.Rule{ReadOnly: &ro}
			if tc == "no policy" {
				rule.ReadOnly = nil
			}
			if tc == "protected" {
				rule.Identity = &invocation.IdentityPolicy{Source: "oauth_subject"}
			}
			s.InvocationSecurity = invocation.Settings{Upstreams: map[string]invocation.UpstreamPolicy{"c": {Rule: rule}}}
			if err := s.PrepareInvocationPlans(); err != nil {
				t.Fatal(err)
			}
			b := singleBinding{server: "support", parent: "p", tool: "overview", digest: "abc", revision: "1", dependency: "customer", upstream: "c", operation: "lookup"}
			grant := b
			h.composite = &singlePublication{snapshot: s, binding: b, grant: &grant, request: func(input json.RawMessage) (string, json.RawMessage, error) {
				if tc == "wrong name" {
					return "lookup", input, nil
				}
				if tc == "revoked" {
					next := *s
					next.Revision++
					provider.snap.Store(&next)
				}
				return "customer", input, nil
			}, result: func(raw json.RawMessage) (json.RawMessage, error) {
				results.Add(1)
				if string(raw) != `{"public":"[REDACTED:secret]"}` {
					t.Errorf("guest received %s", raw)
				}
				return json.RawMessage(`{"summary":true}`), nil
			}}
			switch tc {
			case "no grant":
				h.composite.grant = nil
			case "other digest":
				grant.digest = "old"
			case "other server":
				grant.server = "other"
			case "old snapshot":
				h.composite.snapshot = &config.Snapshot{}
			}
			sid := r.initialize(t)
			_, list := r.rpc(t, "support", sid, mcp.MethodToolsList, nil)
			if list == nil || !strings.Contains(string(list.Result), "summary") || strings.Contains(string(list.Result), "lookup") {
				t.Fatalf("catalog %+v", list)
			}
			_, hidden := r.rpc(t, "support", sid, mcp.MethodToolsCall, map[string]any{"name": "lookup", "arguments": map[string]any{}})
			if hidden != nil && hidden.Error == nil {
				t.Fatal("hidden operation directly accessible")
			}
			success := tc == "ok" || tc == "strict" || tc == "relax" || tc == "capture"
			if (success && tc != "ok") || tc == "audit failure" {
				installStepJournal(t, h, s, tc)
			}
			resp, msg := r.rpc(t, "support", sid, mcp.MethodToolsCall, map[string]any{"name": "summary", "arguments": map[string]any{}})
			if success {
				if msg == nil || msg.Error != nil || !strings.Contains(string(msg.Result), `"summary":true`) || calls.Load() != 1 || results.Load() != 1 {
					t.Fatalf("status %d result %+v calls %d results %d", resp.StatusCode, msg, calls.Load(), results.Load())
				}
			} else {
				var want int32
				if tc == "bad response" {
					want = 1
				}
				status := http.StatusForbidden
				if tc == "revoked" {
					status = http.StatusConflict
				}
				if tc == "bad response" || tc == "audit failure" {
					status = http.StatusOK
				}
				if resp.StatusCode != status || (status == http.StatusOK && (msg == nil || msg.Error == nil)) || calls.Load() != want || results.Load() != 0 {
					t.Fatalf("unexpected dispatch %d %+v calls %d", resp.StatusCode, msg, calls.Load())
				}
			}
		})
	}
}

func installStepJournal(t *testing.T, h *Handler, s *config.Snapshot, mode string) {
	ctx := context.Background()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit = audit.DefaultSettings()
	reject := mode == "audit failure"
	if reject {
		mode = "strict"
		if _, err := pool.Exec(ctx, "ALTER TABLE audit_events ADD CONSTRAINT reject_step CHECK (action <> 'composite/step')"); err != nil {
			t.Fatal(err)
		}
	}
	capture := mode == "capture"
	if capture {
		mode = "strict"
	}
	s.Audit.Scopes["upstream"] = audit.Capture{Request: capture, Response: capture}
	writer, cancel := context.WithCancel(ctx)
	journal := audit.NewRuntime(writer, pool, box, h.Log, mode)
	journal.SetSettings(s.Audit)
	h.Audit = journal
	t.Cleanup(func() {
		cancel()
		<-journal.Done()
		if reject {
			var n int
			if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE scope='virtual' AND stage='outcome' AND status='error'").Scan(&n); err != nil || n != 1 {
				t.Errorf("failed parent outcomes %d err %v", n, err)
			}
			return
		}
		var steps, attempts int
		err := pool.QueryRow(ctx, `SELECT count(distinct s.event_id),count(a.event_id)
 FROM audit_events s JOIN audit_events v ON v.operation_id=s.parent_operation_id AND v.request_id=s.request_id AND v.stage='outcome' AND v.status='ok'
 LEFT JOIN audit_events a ON a.parent_operation_id=s.operation_id AND a.method='GET' AND a.stage='outcome' AND s.stage='outcome'
 WHERE s.action='composite/step' AND s.upstream='accounts' AND s.tool='lookup' AND s.audit_mode=$1 AND (s.stage='admission' OR (s.stage='outcome' AND s.status='ok'))`, mode).Scan(&steps, &attempts)
		if err != nil || steps != 2 || attempts != map[bool]int{true: 1, false: 0}[capture] {
			t.Errorf("step events %d attempts %d err %v", steps, attempts, err)
		}
	})
}
