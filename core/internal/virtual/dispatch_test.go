package virtual

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/agentauth"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testidp"
)

func parallelChecks(t *testing.T, ctx context.Context, want int) {
	t.Helper()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := checkAuthorization(ctx)
			if want == 0 {
				if err != nil {
					t.Errorf("unexpected denial: %v", err)
				}
				return
			}
			var d *denial
			if !errors.Is(err, errAuthorizationChanged) || !errors.As(err, &d) || d.status != want {
				t.Errorf("want denial %d, got %v", want, err)
			}
		}()
	}
	close(start)
	wg.Wait()
}

func sessionGuardFixture(t *testing.T) (context.Context, *dispatchGuard, *memorySessions, *Handler, string) {
	t.Helper()
	sessions := newMemorySessions()
	provider := &checkedSnapshot{}
	snap := &config.Snapshot{Revision: 1}
	provider.snap.Store(snap)
	h := &Handler{Sessions: NewManager(), Snap: provider}
	t.Cleanup(h.Sessions.Close)
	h.Sessions.Store = sessions
	vs := config.VirtualServer{Slug: "support"}
	s, err := h.Sessions.Create(vs.Slug, mcp.ProtocolVersion20250618)
	if err != nil {
		t.Fatal(err)
	}
	s.owner = Owner{Mode: "anonymous"}
	if err = h.Sessions.Persist(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("Mcp-Session-Id", s.id)
	ctx, g := h.dispatchContext(t.Context(), r, snap, vs, s.owner)
	return ctx, g, sessions, h, s.id
}

func TestDispatchSessionWindow(t *testing.T) {
	ctx, g, sessions, _, sid := sessionGuardFixture(t)
	now := time.Now()
	g.now = func() time.Time { return now }
	g.sessionAt = now
	now = now.Add(5*time.Second - time.Nanosecond)
	parallelChecks(t, ctx, 0)
	if n := sessions.loads.Load(); n != 0 {
		t.Fatalf("early refresh: %d", n)
	}
	now = now.Add(time.Nanosecond)
	parallelChecks(t, ctx, 0)
	if n := sessions.loads.Load(); n != 1 {
		t.Fatalf("parallel refresh: %d", n)
	}
	if err := sessions.Delete(ctx, sid); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Second)
	parallelChecks(t, ctx, 404)
	if n := sessions.loads.Load(); n != 2 {
		t.Fatalf("termination loads: %d", n)
	}
}

func TestDispatchInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{{"stale", 503}, {"revision", 409}, {"local", 404}, {"dial", 404}, {"store", 503}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, g, sessions, h, sid := sessionGuardFixture(t)
			g.sessionAt = time.Now()
			switch tc.name {
			case "stale":
				h.Snap.(*checkedSnapshot).stale.Store(true)
			case "revision":
				h.Snap.(*checkedSnapshot).snap.Store(&config.Snapshot{Revision: 2})
			case "local":
				h.Sessions.Delete(sid)
			case "dial", "store":
				if tc.name == "store" {
					sessions.loadErr = errors.New("unavailable")
				} else if err := sessions.Delete(ctx, sid); err != nil {
					t.Fatal(err)
				}
				invalidateDispatch(ctx)
			}
			parallelChecks(t, ctx, tc.status)
			want := int32(0)
			if tc.name == "dial" || tc.name == "store" {
				want = 1
			}
			if n := sessions.loads.Load(); n != want {
				t.Fatalf("loads=%d want %d", n, want)
			}
		})
	}
}

type blockedSessionLoad struct {
	*memorySessions
	started, release chan struct{}
}

func (s *blockedSessionLoad) Load(ctx context.Context, id string) (Record, bool, error) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return Record{}, false, ctx.Err()
	}
	return s.memorySessions.Load(ctx, id)
}

func TestDispatchDuringRefresh(t *testing.T) {
	for _, change := range []string{"dial", "revision"} {
		t.Run(change, func(t *testing.T) {
			ctx, _, sessions, h, _ := sessionGuardFixture(t)
			block := &blockedSessionLoad{sessions, make(chan struct{}, 1), make(chan struct{})}
			h.Sessions.Store = block
			result := make(chan error, 1)
			go func() { result <- checkAuthorization(ctx) }()
			select {
			case <-block.started:
			case <-time.After(2 * time.Second):
				t.Fatal("refresh did not start")
			}
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if !errors.Is(checkAuthorization(cancelled), context.Canceled) {
				t.Fatal("cancelled waiter continued")
			}
			if change == "dial" {
				invalidateDispatch(ctx)
			} else {
				h.Snap.(*checkedSnapshot).snap.Store(&config.Snapshot{Revision: 2})
			}
			close(block.release)
			err := <-result
			if change == "dial" {
				if err != nil || sessions.loads.Load() != 2 {
					t.Fatalf("dial invalidation lost: %v, loads %d", err, sessions.loads.Load())
				}
			} else if !errors.Is(err, errAuthorizationChanged) {
				t.Fatalf("revision changed during refresh: %v", err)
			}
		})
	}
}

type countedRevocations struct {
	calls   atomic.Int32
	revoked atomic.Bool
}

func (r *countedRevocations) Revoked(context.Context, []byte) (bool, error) {
	r.calls.Add(1)
	return r.revoked.Load(), nil
}

func TestDispatchTokenWindow(t *testing.T) {
	idp := testidp.New(t)
	rev := &countedRevocations{}
	verifier, err := agentauth.NewVerifier(t.Context(), agentauth.Config{Issuer: idp.URL(), Audience: "vmcp-gateway", Revocations: rev})
	if err != nil {
		t.Fatal(err)
	}
	h := newRig(t).handler
	defer h.Sessions.Close()
	h.JWT = verifier
	snap := h.Snap.Snapshot()
	vs := snap.VirtualServers["support"]
	vs.AuthRequired = true
	snap.Bindings = []config.Binding{{ID: "binding", Slug: "chat", Conditions: []config.Condition{{Claim: "scope", Op: agentauth.OpContains, Value: "chat"}}, Servers: map[string]bool{vs.Slug: true}}}
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("Authorization", "Bearer "+idp.Mint(t, testidp.Token{Claims: map[string]any{"scope": "chat"}}))
	owner, d := h.verifyCaller(r, vs, snap)
	if d != nil {
		t.Fatal(d)
	}
	now := time.Now()
	ctx, g := h.dispatchContext(r.Context(), r, snap, vs, owner)
	if !g.expiry.After(now) {
		t.Fatal("verified expiry missing")
	}
	g.now = func() time.Time { return now }
	g.credentialAt = now
	rev.revoked.Store(true)
	now = now.Add(49 * time.Millisecond)
	parallelChecks(t, ctx, 0)
	now = now.Add(time.Millisecond)
	parallelChecks(t, ctx, 401)
	if n := rev.calls.Load(); n != 2 {
		t.Fatalf("want initial and one revocation lookup, got %d", n)
	}
	w := httptest.NewRecorder()
	writeDenial(w, checkAuthorization(ctx))
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") {
		t.Fatal("lost challenge")
	}
	ctx, g = h.dispatchContext(r.Context(), r, snap, vs, owner)
	g.now = func() time.Time { return g.expiry }
	g.credentialAt = g.expiry.Add(-time.Millisecond)
	parallelChecks(t, ctx, 401)
	if rev.calls.Load() != 2 {
		t.Fatal("expired token hit database")
	}
}

func TestDispatchAgentExpiryAndStepUp(t *testing.T) {
	h := newRig(t).handler
	defer h.Sessions.Close()
	snap := h.Snap.Snapshot()
	vs := snap.VirtualServers["support"]
	vs.AuthRequired = true
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("Authorization", "Bearer sample")
	expiry := time.Now().Add(time.Hour)
	snap.AgentKeys = map[string]config.AgentKey{string(store.AgentKeyDigest("sample")): {ID: "key", Servers: map[string]bool{vs.Slug: true}, ExpiresAt: &expiry}}
	owner, d := h.verifyCaller(r, vs, snap)
	if d != nil {
		t.Fatal(d)
	}
	ctx, _ := h.dispatchContext(t.Context(), r, snap, vs, owner)
	expiry = time.Now().Add(-time.Second)
	parallelChecks(t, ctx, 401)
	msg, _ := mcp.NewRequest(mcp.NewIntID(1), mcp.MethodToolsCall, nil)
	rule := invocation.Rule{Identity: &invocation.IdentityPolicy{Source: "oauth_subject"}, StepUp: &invocation.StepUp{AcceptedACR: []string{"mfa"}, MaxAge: 60}}
	ctx = invocationGuard(t.Context(), msg, rule)
	parallelChecks(t, ctx, 401)
	w := httptest.NewRecorder()
	writeDenial(w, checkAuthorization(ctx))
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") != rule.StepUp.Challenge() || !strings.Contains(w.Body.String(), "insufficient_user_authentication") {
		t.Fatal("lost step-up response")
	}
}

func TestJWKSFailureIsLoggedOnlyForOperator(t *testing.T) {
	idp := testidp.New(t)
	h := newRig(t).handler
	defer h.Sessions.Close()
	v, err := agentauth.NewVerifier(t.Context(), agentauth.Config{Issuer: idp.URL(), Audience: "vmcp-gateway"})
	if err != nil {
		t.Fatal(err)
	}
	h.JWT = v
	var logs bytes.Buffer
	h.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	snap := h.Snap.Snapshot()
	vs := snap.VirtualServers["support"]
	vs.AuthRequired = true
	token := idp.Mint(t, testidp.Token{})
	idp.Srv.Close()
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	_, denied := h.verifyCaller(r, vs, snap)
	w := httptest.NewRecorder()
	writeDenial(w, denied)
	if w.Code != 401 || w.Body.String() != "invalid access token\n" || !strings.Contains(w.Header().Get("WWW-Authenticate"), "invalid_token") {
		t.Fatalf("changed denial: %v", w)
	}
	if got := logs.String(); !strings.Contains(got, "jwks_fetch") || !strings.Contains(got, "fetching keys") || strings.Contains(got, token) {
		t.Fatal("missing JWKS diagnostics or leaked credential")
	}
}
