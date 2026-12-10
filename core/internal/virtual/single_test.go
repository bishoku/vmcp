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
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/pii"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestSinglePublication(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8,::1/128")
	for _, tc := range []string{
		"ok", "strict", "relax", "relax capture", "relax quota", "capture", "audit failure",
		"missing source", "missing target", "other team", "other revision", "other digest", "other server", "old snapshot", "changed binding", "other tenant", "wrong name",
		"policy veto", "write", "post", "protected", "bad response", "revoked", "contract drift",
		"masked child", "masked argument", "masked output", "missing output schema",
		"quota", "audit quota", "no limiter", "deadline", "input budget", "reply budget", "output budget",
	} {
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
			if tc == "masked argument" {
				op.Parameters = []restapi.Parameter{{Name: "q", In: "query", Required: true, Schema: json.RawMessage(`{"type":"string","pattern":"^secret[0-9]+$"}`)}}
			}
			if tc == "masked child" {
				op.ResponseSchema = json.RawMessage(`{"type":"object","required":["public","private"],"properties":{"public":{"type":"string","pattern":"^secret[0-9]+$"},"private":{"type":"string"}}}`)
			}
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
			mask, err := pii.Compile(pii.Config{Enabled: true, MaskArguments: true, CustomRules: []pii.Rule{{Name: "secret", Pattern: "secret[0-9]+"}}})
			if err != nil {
				t.Fatal(err)
			}
			output := json.RawMessage(`{"type":"object","required":["result"],"properties":{"result":{"type":"object","required":["summary"],"properties":{"summary":{"type":"boolean"}}}}}`)
			if tc == "missing output schema" {
				output = nil
			}
			if tc == "masked output" {
				output = json.RawMessage(`{"type":"object","required":["result"],"properties":{"result":{"type":"string","pattern":"^secret[0-9]+$"}}}`)
			}
			s.VirtualServers["support"] = config.VirtualServer{Slug: "support", PII: mask, Tools: []config.VirtualTool{{UpstreamID: "p", UpstreamName: "overview", Tool: mcp.Tool{Name: "summary", OutputSchema: output, InputSchema: json.RawMessage(`{"type":"object"}`)}}}}
			ro := true
			rule := invocation.Rule{ReadOnly: &ro}
			if tc == "policy veto" {
				rule.ReadOnly = new(false)
			}
			if tc == "protected" {
				rule.Identity = &invocation.IdentityPolicy{Source: "oauth_subject"}
			}
			s.InvocationSecurity = invocation.Settings{Upstreams: map[string]invocation.UpstreamPolicy{"c": {Rule: rule}}}
			if err := s.PrepareInvocationPlans(); err != nil {
				t.Fatal(err)
			}
			b := singleBinding{server: "support", parent: "p", tool: "overview", digest: "abc", revision: 1, dependency: "customer", upstream: "c", operation: "lookup"}
			dep, err := compiled.PrepareDependency("lookup")
			if err != nil {
				t.Fatal(err)
			}
			b.contract = dep.Contract
			if tc == "contract drift" {
				b.contract.Public[0] ^= 1
			}
			source := composite.Source{Digest: b.digest, Revision: b.revision, OwnerTeam: "crm"}
			ownerTeam := "crm"
			child.RESTQuota = restapi.Quota{Concurrent: 1, PerMinute: 1}
			s.Upstreams["c"] = child
			if tc == "ok" {
				source.OwnerTeam = ""
			}
			if tc == "other team" {
				ownerTeam = "sales"
			}
			if tc == "other digest" {
				source.Digest = "old"
			}
			if tc == "other revision" {
				source.Revision++
			}
			s.CompositeSources = map[string]composite.Source{"p": source}
			s.RESTOwners = map[string]string{"c": ownerTeam}
			h.Limiter = ratelimit.NewLocal()
			h.composite = &singlePublication{binding: b, limits: invocationLimits{Timeout: 2 * time.Second, Bytes: 1 << 20}, request: func(ctx context.Context, input json.RawMessage) (string, json.RawMessage, error) {
				if tc == "deadline" {
					<-ctx.Done()
				}
				if tc == "masked argument" {
					return "customer", json.RawMessage(`{"q":"secret123"}`), nil
				}
				if tc == "wrong name" {
					return "lookup", input, nil
				}
				if tc == "revoked" {
					next := *s
					next.Revision++
					provider.snap.Store(&next)
				}
				return "customer", input, nil
			}, result: func(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
				results.Add(1)
				if string(raw) != `{"public":"[REDACTED:secret]"}` {
					t.Errorf("guest received %s", raw)
				}
				if tc == "masked output" {
					return json.RawMessage(`"secret123"`), nil
				}
				return json.RawMessage(`{"summary":true}`), nil
			}}
			switch tc {
			case "missing source":
				delete(s.CompositeSources, "p")
			case "missing target":
				delete(s.RESTOwners, "c")
			case "other server":
				h.composite.binding.server = "other"
			case "no limiter":
				h.Limiter = nil
			case "deadline":
				h.composite.limits.Timeout = 10 * time.Millisecond
			case "input budget":
				h.composite.limits.Bytes = 1
			case "reply budget":
				h.composite.limits.Bytes = 16
			case "output budget":
				h.composite.limits.Bytes = 45
			}
			prepErr := h.composite.prepare(s, "summary")
			invalid := false
			switch tc {
			case "missing source", "missing target", "other team", "other revision", "other digest", "other server", "other tenant", "policy veto", "write", "post", "protected", "contract drift", "missing output schema":
				invalid = true
			}
			if (prepErr != nil) != invalid {
				t.Fatalf("publication preparation: %v", prepErr)
			}
			if tc == "changed binding" {
				h.composite.binding.operation = "redirected"
			}
			if tc == "old snapshot" {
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
			success := tc == "ok" || tc == "strict" || tc == "relax" || tc == "capture" || tc == "relax capture"
			if (success && tc != "ok") || tc == "audit failure" || tc == "audit quota" || tc == "relax quota" || tc == "reply budget" {
				installStepJournal(t, h, s, tc)
			}
			if tc == "quota" || tc == "audit quota" || tc == "relax quota" {
				release, err := h.admitTarget(context.Background(), child.Tenant, child.ID, child.RESTQuota)
				if err != nil {
					t.Fatal(err)
				}
				release()
			}
			resp, msg := r.rpc(t, "support", sid, mcp.MethodToolsCall, map[string]any{"name": "summary", "arguments": map[string]any{}})
			if success {
				if msg == nil || msg.Error != nil || !strings.Contains(string(msg.Result), `"summary":true`) || calls.Load() != 1 || results.Load() != 1 {
					t.Fatalf("status %d result %+v calls %d results %d", resp.StatusCode, msg, calls.Load(), results.Load())
				}
			} else {
				var want, delivered int32
				status := http.StatusForbidden
				switch tc {
				case "revoked":
					status = http.StatusConflict
				case "no limiter":
					status = http.StatusServiceUnavailable
				case "quota", "audit quota", "relax quota":
					status = http.StatusTooManyRequests
					if resp.Header.Get("Retry-After") == "" {
						t.Error("missing retry hint")
					}
				case "deadline", "input budget", "audit failure", "masked argument":
					status = http.StatusOK
				case "bad response", "masked child", "reply budget":
					status = http.StatusOK
					want = 1
				case "masked output", "output budget":
					status = http.StatusOK
					want = 1
					delivered = 1
				}
				if resp.StatusCode != status || (status == http.StatusOK && (msg == nil || msg.Error == nil)) || calls.Load() != want || results.Load() != delivered {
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
	quota := mode == "audit quota"
	if quota {
		mode = "strict"
	}
	if mode == "relax quota" {
		quota = true
		mode = "relax"
	}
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
	failedAfterHTTP := mode == "reply budget"
	mergedCapture := mode == "relax capture" || failedAfterHTTP
	if mergedCapture {
		mode = "relax"
		capture = true
	}
	s.Audit.Scopes["upstream"] = audit.Capture{Request: capture || quota, Response: capture || quota}
	s.Audit.Local = map[string]audit.LocalCapture{"": {Tools: map[string]audit.Capture{"lookup": s.Audit.Scopes["upstream"]}}}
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
		if failedAfterHTTP {
			var n int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE stage='outcome' AND status='error' AND step_detail->>'httpStatus'='200' AND step_detail->>'failedAt'='budget' AND payload_state='captured'`).Scan(&n); err != nil || n != 1 {
				t.Errorf("post-HTTP failure evidence %d err %v", n, err)
			}
			return
		}
		if quota {
			if mode == "relax" {
				var n int
				if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='composite/step' AND step_detail->>'dispatched'='false' AND payload_state='empty'`).Scan(&n); err != nil || n != 2 {
					t.Errorf("pre-dispatch metadata %d err %v", n, err)
				}
			}
			var denied, attempts int
			err := pool.QueryRow(ctx, `SELECT count(distinct s.event_id),count(a.event_id)
 FROM audit_events s JOIN audit_events v ON v.operation_id=s.parent_operation_id AND v.stage='outcome' AND v.status='denied'
 LEFT JOIN audit_events a ON a.parent_operation_id=s.operation_id
 WHERE s.action='composite/step' AND s.stage='outcome' AND s.status='denied' AND s.reason='REST target quota exceeded'`).Scan(&denied, &attempts)
			if err != nil || denied != 1 || attempts != 0 {
				t.Errorf("quota denials %d protocol events %d err %v", denied, attempts, err)
			}
			return
		}
		if mode == "relax" {
			var total, payloads, measured int
			err := pool.QueryRow(ctx, `SELECT count(*),count(p.event_id) FILTER(WHERE s.scope='upstream'),count(*) FILTER(WHERE s.stage='outcome' AND s.step_detail->>'httpStatus'='200' AND s.step_detail->>'dispatched'='true' AND s.step_detail->>'method'='GET' AND (s.step_detail->>'durationUs')::int>0) FROM audit_events s LEFT JOIN audit_payloads p USING(event_id)`).Scan(&total, &payloads, &measured)
			if err != nil || total != 4 || measured != 1 || payloads != map[bool]int{true: 2}[mergedCapture] {
				t.Errorf("merged total %d payloads %d measured %d err %v", total, payloads, measured, err)
			}
		}
		var steps, attempts int
		err := pool.QueryRow(ctx, `SELECT count(distinct s.event_id),count(a.event_id)
 FROM audit_events s JOIN audit_events v ON v.operation_id=s.parent_operation_id AND v.request_id=s.request_id AND v.stage='outcome' AND v.status='ok'
 LEFT JOIN audit_events a ON a.parent_operation_id=s.operation_id AND a.method='GET' AND a.stage='outcome' AND s.stage='outcome'
 WHERE s.action='composite/step' AND s.upstream='accounts' AND s.tool='lookup' AND s.audit_mode=$1 AND (s.stage='admission' OR (s.stage='outcome' AND s.status='ok'))`, mode).Scan(&steps, &attempts)
		if err != nil || steps != 2 || attempts != map[bool]int{true: 1, false: 0}[capture && !mergedCapture] {
			t.Errorf("step events %d attempts %d err %v", steps, attempts, err)
		}
	})
}
