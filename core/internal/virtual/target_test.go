package virtual

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

func TestParallelRESTTargetIsolation(t *testing.T) {
	ctx, g, sessions, _, _ := sessionGuardFixture(t)
	g.sessionAt = time.Now()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	incoming := http.Header{"X-East": {"one"}, "X-West": {"two"}}
	meta := json.RawMessage(`{"east/context":{"token":"alpha"},"west/context":{"token":"beta"}}`)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, value, other := "alpha", "one", "West"
		if r.URL.Path == "/west" {
			token, value, other = "beta", "two", "East"
		}
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-Selected") != value || r.Header.Get("X-"+other) != "" {
			t.Error("wrong target credentials or header mapping")
		}
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	compiled, err := restapi.Compile(srv.URL, restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{
		{Name: "east", Enabled: true, Method: "GET", Path: "/east"}, {Name: "west", Enabled: true, Method: "GET", Path: "/west"},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{}
	var wg sync.WaitGroup
	for _, name := range []string{"east", "west"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			up := config.Upstream{ID: name, Slug: name, Kind: "rest", URL: srv.URL, REST: compiled,
				CallerContext:         &callercontext.Config{Enabled: true, Namespaces: []callercontext.Namespace{{MetaKey: name + "/context", Fields: []callercontext.Field{{Name: "token", Required: true, Header: "Authorization", Bearer: true}}}}},
				RequestHeaderMappings: []callercontext.HeaderMapping{{Source: "X-" + name, Target: "X-Selected", Required: true}}}
			target, err := prepareTarget(up, meta, incoming)
			if err != nil {
				t.Error(err)
				return
			}
			child, done := target.bind(ctx)
			defer done()
			parentDeadline, _ := ctx.Deadline()
			if deadline, ok := child.Deadline(); !ok || !deadline.Equal(parentDeadline) {
				t.Error("target extended parent deadline")
			}
			err = h.runREST(child, up, name, json.RawMessage(`{}`), restapi.Identity{}, func(result restapi.OperationResult) error {
				if result.IsError() {
					t.Error("operation failed")
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Error("targets did not overlap")
			close(release)
			wg.Wait()
			return
		}
	}
	close(release)
	wg.Wait()
	if n := sessions.loads.Load(); n != 0 {
		t.Fatalf("extra session reads: %d", n)
	}
}

func TestTargetClearsUnselectedHeadersAndInheritsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = callercontext.WithHeaders(ctx, http.Header{"Authorization": {"private"}})
	target, err := prepareTarget(config.Upstream{Kind: "rest"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	child, done := target.bind(ctx)
	defer done()
	req := httptest.NewRequest("GET", "/", nil)
	callercontext.ApplyHeaders(child, req)
	if req.Header.Get("Authorization") != "" {
		t.Fatal("inherited target credential")
	}
	cancel()
	if child.Err() != context.Canceled {
		t.Fatal("parent cancellation lost")
	}
}
