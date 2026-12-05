package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

func TestRESTExecutionBoundaries(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	for _, tc := range []struct {
		name             string
		denyAt           int
		open             bool
		wantErr          error
		checks, requests int
	}{
		{"success", 0, false, nil, 2, 1},
		{"denied before breaker", 1, true, errAuthorizationChanged, 1, 0},
		{"open breaker", 0, true, errCircuitOpen, 1, 0},
		{"revoked before dispatch", 2, false, errAuthorizationChanged, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("X-VMCP-Agent-Id") != "key" || r.Header.Get("X-VMCP-Virtual-Server") != "support" {
					t.Error("missing verified identity")
				}
				_, _ = w.Write([]byte(`{"id":9007199254740993,"hidden":true}`))
			}))
			defer srv.Close()
			compiled, err := restapi.Compile(srv.URL, restapi.Config{
				Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, ForwardIdentity: true, RequireIdentity: true,
				Operations: []restapi.Operation{{Name: "lookup", Enabled: true, Method: "GET", Path: "/", ResponseSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}}}`), ResponseFields: []string{"id"}}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			up := config.Upstream{ID: "u", Slug: "api", URL: srv.URL, REST: compiled}
			h := Handler{Breakers: resilience.NewRegistry(1, time.Minute)}
			br := h.Breakers.Get(up.ID)
			if tc.open {
				br.Failure()
			}
			checks, consumed := 0, 0
			ctx := context.WithValue(t.Context(), authorizationGuardKey{}, func(context.Context) error {
				checks++
				if checks == tc.denyAt {
					return errAuthorizationChanged
				}
				return nil
			})
			identity := restIdentity(Owner{Mode: "agent-key", CredentialID: "key"}, "tenant", "support")
			err = h.runREST(ctx, up, "lookup", json.RawMessage(`{}`), identity, func(result restapi.OperationResult) error {
				consumed++
				value, ok := result.Value.(map[string]any)
				if result.IsError() || !ok || len(value) != 1 || value["id"] != json.Number("9007199254740993") {
					t.Errorf("unexpected projected result: %+v", result)
				}
				return nil
			})
			if !errors.Is(err, tc.wantErr) || checks != tc.checks || int(requests.Load()) != tc.requests || consumed != tc.requests {
				t.Fatalf("err=%v checks=%d requests=%d consumed=%d", err, checks, requests.Load(), consumed)
			}
			if (br.State() == resilience.Open) != tc.open {
				t.Fatalf("unexpected breaker state %s", br.State())
			}
		})
	}
}

// A transport failure is eligible for replay on some MCP targets. A REST
// operation must leave the retry loop even when the inherited rule says once.
func TestRESTTransportFailureNeverEntersMCPRetry(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	compiled, err := restapi.Compile(srv.URL, restapi.Config{
		Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3,
		Operations: []restapi.Operation{{Name: "write", Enabled: true, Method: "POST", Path: "/", BodySchema: json.RawMessage(`{"type":"object"}`)}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := Handler{Breakers: resilience.NewRegistry(2, time.Minute)}
	up := config.Upstream{ID: "u", Slug: "api", URL: srv.URL, REST: compiled}
	ctx := context.WithValue(t.Context(), retryInvocationKey{}, "once")
	var execution *restapi.ExecutionError
	for attempt := 1; attempt <= 2; attempt++ {
		raw, err := h.callResilient(ctx, &Session{}, up, config.VirtualTool{UpstreamName: "write"}, json.RawMessage(`{}`))
		if raw != nil || !errors.As(err, &execution) || execution.Stage != "request" || int(calls.Load()) != attempt {
			t.Fatalf("attempt %d: response=%s err=%v dispatches=%d", attempt, raw, err, calls.Load())
		}
	}
	if h.Breakers.Get(up.ID).State() != resilience.Open {
		t.Fatal("transport failures did not open the breaker")
	}
}

// Advance only the request's session clock while the real OAuth client waits.
// The second guard must notice policy changes even inside the session window.
func TestRESTDispatchAfterTokenWait(t *testing.T) {
	for _, tc := range []struct {
		name         string
		wait         time.Duration
		loads, calls int32
	}{
		{"warm", time.Second, 0, 1}, {"revision", time.Second, 0, 0}, {"terminated", 5 * time.Second, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, g, sessions, h, sid := sessionGuardFixture(t)
			start := time.Now()
			var elapsed atomic.Int64
			g.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
			g.sessionAt = start
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/token" {
					switch tc.name {
					case "revision":
						h.Snap.(*checkedSnapshot).snap.Store(&config.Snapshot{Revision: 2})
					case "terminated":
						if err := sessions.Delete(ctx, sid); err != nil {
							t.Error(err)
						}
					}
					elapsed.Store(int64(tc.wait))
					_, _ = w.Write([]byte(`{"access_token":"fixture","token_type":"Bearer","expires_in":3600}`))
					return
				}
				calls.Add(1)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			compiled, err := restapi.Compile(srv.URL, restapi.Config{
				Auth:              restapi.Auth{Type: "oauth2", TokenURL: srv.URL + "/token", ClientID: t.Name(), ClientSecret: "fixture", TokenAuthMethod: "client_secret_basic"},
				AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{{Name: "read", Enabled: true, Method: "GET", Path: "/read"}},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			up := config.Upstream{ID: "target", Slug: "target", Kind: "rest", URL: srv.URL, REST: compiled}
			err = h.runREST(ctx, up, "read", json.RawMessage(`{}`), restapi.Identity{}, func(result restapi.OperationResult) error {
				if result.IsError() {
					t.Error("unexpected tool failure")
				}
				return nil
			})
			if (tc.calls == 1 && err != nil) || (tc.calls == 0 && !errors.Is(err, errAuthorizationChanged)) || calls.Load() != tc.calls || sessions.loads.Load() != tc.loads || elapsed.Load() == 0 {
				t.Fatalf("err=%v calls=%d session reads=%d", err, calls.Load(), sessions.loads.Load())
			}
		})
	}
}
