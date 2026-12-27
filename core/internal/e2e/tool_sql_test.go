package e2e

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/virtual"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pin a real loaded snapshot so background refresh and fixture setup never
// contribute to the per-request session and audit SQL counts.
type budgetSnapshot struct{ s *config.Snapshot }

func (b budgetSnapshot) Snapshot() *config.Snapshot                    { return b.s }
func (b budgetSnapshot) AuthorizedSnapshot() (*config.Snapshot, error) { return b.s, nil }

// Slow requests can legitimately refresh the session after the five-second
// freshness window. Count actual session reads so only those reads can be
// charged separately, never arbitrary extra queries on a slow CI worker.
type budgetSessions struct {
	virtual.PGSessionStore
	loads atomic.Int64
}

func (s *budgetSessions) Load(ctx context.Context, id string) (virtual.Record, bool, error) {
	s.loads.Add(1)
	return s.PGSessionStore.Load(ctx, id)
}

func TestToolCallSQLBudget(t *testing.T)                { testToolCallSQLBudget(t, false) }
func TestToolCallSQLBudgetWithTargetQuota(t *testing.T) { testToolCallSQLBudget(t, true) }

func testToolCallSQLBudget(t *testing.T, limited bool) {
	e := setup(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(500)
			return
		}
		_, _ = io.WriteString(w, `{"answer":42}`)
	}))
	defer api.Close()
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{
		{Name: "answer", Enabled: true, Method: "GET", Path: "/answer"},
		{Name: "fail", Enabled: true, Method: "GET", Path: "/fail"},
	}}
	db := &store.Store{Pool: e.pool, Box: e.syncer.Box}
	if err := db.Do(e.ctx, func(tx *store.Tx) error {
		if _, _, err := tx.PutUpstream(e.ctx, "rest", store.UpstreamInput{Kind: "rest", REST: &cfg, Name: "REST", URL: api.URL, Transport: "streamable_http", Enabled: true}, nil, true); err != nil {
			return err
		}
		_, _, err := tx.PutVirtualServer(e.ctx, "budget", store.VirtualServerInput{Name: "Budget", Enabled: true, AuthRequired: true,
			Guidance: &config.Guidance{
				Resources: []config.LocalResource{{Name: "guide", Enabled: true, MimeType: "text/plain", Text: "Welcome"}},
				Prompts:   []config.LocalPrompt{{Name: "hello", Enabled: true, Messages: []config.PromptMessage{{Role: "user", Text: "Hello"}}}},
			}, Tools: []store.ToolSelection{
				{Upstream: "rest", Tool: "answer", Alias: "answer"}, {Upstream: "rest", Tool: "fail", Alias: "fail"}, {Upstream: "alpha", Tool: "add", Alias: "add"},
			}}, nil, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if limited {
		e.exec(t, `UPDATE upstreams SET rest_concurrent=2,rest_per_minute=1000 WHERE slug='rest'`)
	}
	const token = "synthetic-budget-key"
	e.exec(t, `INSERT INTO agent_keys(tenant_id,slug,key_hash,key_prefix) SELECT id,'budget-key',$1,'synthetic' FROM tenants WHERE slug='default'`, store.HashKey(token))
	e.exec(t, `INSERT INTO agent_key_servers(agent_key_id,virtual_server_id) SELECT k.id,v.id FROM agent_keys k CROSS JOIN virtual_servers v WHERE k.slug='budget-key' AND v.slug='budget'`)
	// Warm v3 ceilings include one append per strict evidence boundary.
	for _, profile := range []struct {
		name, modern, mode                         string
		capture                                    bool
		restSQL, restAcquires, mcpSQL, mcpAcquires int64
	}{
		{"session", "0", "strict", false, 3, 3, 3, 3},
		{"session-capture", "0", "strict", true, 5, 5, 5, 5},
		{"stateless", "1", "strict", false, 2, 2, 2, 2},
		{"stateless-capture", "1", "strict", true, 4, 4, 6, 6},
		{"default-session", "0", "", false, 1, 1, 1, 1},
		{"default-session-capture", "0", "", true, 1, 1, 1, 1},
		{"default-stateless", "1", "", false, 0, 0, 0, 0},
		{"default-stateless-capture", "1", "", true, 0, 0, 0, 0},
	} {
		t.Run(profile.name, func(t *testing.T) {
			t.Setenv("VMCP_MCP_20260728", profile.modern)
			snap, err := store.LoadSnapshot(e.ctx, e.pool, e.syncer.Box)
			if err != nil {
				t.Fatal(err)
			}
			if limited {
				found := false
				for _, u := range snap.Upstreams {
					if u.Slug == "rest" && u.RESTQuota == (restapi.Quota{Concurrent: 2, PerMinute: 1000}) {
						found = true
					}
				}
				if !found {
					t.Fatal("REST target quota missing from snapshot")
				}
			}
			snap.Audit.Mode = profile.mode
			for _, scope := range []string{"virtual", "upstream"} {
				snap.Audit.Scopes[scope] = audit.Capture{Request: profile.capture, Response: profile.capture}
			}
			optInCapture(snap)
			queries := &performanceQueries{}
			poolConfig := e.pool.Config()
			poolConfig.ConnConfig.Tracer = queries
			pool, err := pgxpool.NewWithConfig(e.ctx, poolConfig)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			ctx, cancel := context.WithCancel(e.ctx)
			// Hold the only journal connection in default mode. Calls must finish
			// without waiting for a write. Count foreground SQL separately, then
			// release the connection and require a clean drain.
			journal := pool
			var held *pgxpool.Conn
			if profile.mode == "" {
				cfg := e.pool.Config()
				cfg.MaxConns = 1
				cfg.MinConns = 0
				journal, err = pgxpool.NewWithConfig(e.ctx, cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer journal.Close()
				held, err = journal.Acquire(ctx)
				if err != nil {
					t.Fatal(err)
				}
			}
			recorder := audit.NewRuntime(ctx, journal, e.syncer.Box, log, "")
			defer func() {
				if held != nil {
					if recorder.Stats().Pending == 0 {
						t.Error("expected queued audit evidence")
					}
					held.Release()
				}
				cancel()
				<-recorder.Done()
				if s := recorder.Stats(); s.Dropped != 0 || s.Pending != 0 {
					t.Errorf("audit drain: %+v", s)
				}
			}()
			recorder.SetSettings(snap.Audit)
			sessions := virtual.NewManager()
			tracked := &budgetSessions{PGSessionStore: virtual.PGSessionStore{Pool: pool}}
			sessions.Store = tracked
			defer sessions.Close()
			mux := http.NewServeMux()
			// Exercise the existing budgets with composite execution configured.
			// Neither ordinary tool kind should even consult runtime readiness.
			(&virtual.Handler{Snap: budgetSnapshot{snap}, Limiter: ratelimit.NewLocal(), Sessions: sessions, Audit: recorder, Log: log,
				CompositeLookup: func(composite.Ticket) composite.Invoker {
					t.Error("ordinary tool consulted composite runtime")
					return nil
				},
			}).Register(mux)
			server := httptest.NewServer(mux)
			defer server.Close()
			client := upstream.NewClient(server.URL+"/mcp/v1/virtual/budget", map[string]string{"Authorization": "Bearer " + token}, nil)
			if _, err := client.Initialize(ctx); err != nil {
				t.Fatal(err)
			}
			defer client.Close(ctx)
			if (client.SessionID() == "") != (profile.modern == "1") {
				t.Fatal("unexpected session mode")
			}
			if profile.modern == "1" {
				for _, op := range []struct {
					method string
					params map[string]string
				}{
					{"resources/list", map[string]string{}}, {"prompts/list", map[string]string{}},
					{"resources/read", map[string]string{"uri": config.LocalResourceURI("guide")}},
					{"prompts/get", map[string]string{"name": config.LocalPromptName("hello")}},
				} {
					q, a := queries.queries.Load(), pool.Stat().AcquireCount()
					if _, err := client.Call(ctx, op.method, op.params); err != nil {
						t.Fatalf("%s: %v", op.method, err)
					}
					sql, acquires := queries.queries.Load()-q, pool.Stat().AcquireCount()-a
					var limit int64
					if len(op.params) > 0 {
						limit = profile.restSQL
					}
					if sql > limit || acquires > limit {
						t.Fatalf("%s SQL=%d acquires=%d budget=%d", op.method, sql, acquires, limit)
					}
				}
			}
			for _, tc := range []struct {
				name, args          string
				fail                bool
				maxSQL, maxAcquires int64
			}{
				{"answer", "{}", false, profile.restSQL, profile.restAcquires},
				{"fail", "{}", true, profile.restSQL, profile.restAcquires},
				{"add", `{"a":1,"b":2}`, false, profile.mcpSQL, profile.mcpAcquires},
			} {
				invoke := func() {
					t.Helper()
					if got := call(t, client, tc.name, tc.args); got.IsError != tc.fail {
						t.Fatalf("%s: %+v", tc.name, got)
					}
				}
				// Exclude initialization, discovery and first-use connections.
				invoke()
				for range 3 {
					q, a, loads := queries.queries.Load(), pool.Stat().AcquireCount(), tracked.loads.Load()
					start := time.Now()
					invoke()
					sql, acquires := queries.queries.Load()-q, pool.Stat().AcquireCount()-a
					var refresh int64
					if profile.modern == "0" && time.Since(start) >= 5*time.Second {
						refresh = max(0, tracked.loads.Load()-loads-1)
					}
					t.Logf("%s SQL=%d acquires=%d session refreshes=%d", tc.name, sql, acquires, refresh)
					minimum := int64(1)
					if profile.mode == "" && profile.modern == "1" {
						minimum = 0
					}
					if sql < minimum || acquires < minimum || sql > tc.maxSQL+refresh || acquires > tc.maxAcquires+refresh {
						t.Fatalf("%s SQL=%d acquires=%d, budget %d/%d plus %d session refreshes", tc.name, sql, acquires, tc.maxSQL, tc.maxAcquires, refresh)
					}
				}
			}
		})
	}
}

func optInCapture(s *config.Snapshot) {
	for _, v := range s.VirtualServers {
		s.Audit.Local[v.AuditDomain.ResourceID] = audit.LocalCapture{Server: s.Audit.Scopes["virtual"]}
		for _, tool := range v.Tools {
			c := s.Audit.Local[tool.UpstreamID]
			if c.Tools == nil {
				c.Tools = map[string]audit.Capture{}
			}
			c.Tools[tool.UpstreamName] = s.Audit.Scopes["upstream"]
			s.Audit.Local[tool.UpstreamID] = c
		}
	}
	for id, u := range s.Upstreams {
		if u.REST != nil {
			c := audit.LocalCapture{Tools: map[string]audit.Capture{}}
			for name := range u.REST.Operations {
				c.Tools[name] = s.Audit.Scopes["upstream"]
			}
			s.Audit.Local[id] = c
		}
	}
}
