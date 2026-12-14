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
			target, err := prepareTarget(config.VirtualServer{}, up, meta, incoming)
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
	target, err := prepareTarget(config.VirtualServer{}, config.Upstream{Kind: "rest"}, nil, nil)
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

func TestVirtualServerMetadataIsolation(t *testing.T) {
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "127.0.0.0/8")
	var wg sync.WaitGroup
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := map[string]string{"/alpha": "Bearer AAA", "/beta": "Bearer BBB", "/sonar": ""}
		if value, ok := expected[r.URL.Path]; !ok || value != r.Header.Get("Authorization") || len(r.Header.Values("Authorization")) > 1 {
			t.Error("wrong credentials for", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 4}
	for _, name := range []string{"alpha", "beta", "sonar"} {
		cfg.Operations = append(cfg.Operations, restapi.Operation{Name: name, Method: "GET", Path: "/" + name, Enabled: true})
	}
	rest, err := restapi.Compile(srv.URL, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	bit := config.Upstream{Kind: "rest", ID: "bitbucket", REST: rest, CallerContext: &callercontext.Config{Enabled: true, Namespaces: []callercontext.Namespace{{MetaKey: callercontext.Internal, Fields: []callercontext.Field{{Name: "pat", Header: "Authorization", Required: true}}}}}}
	sonar := config.Upstream{Kind: "rest", ID: "sonar", REST: rest, CallerContext: &callercontext.Config{Enabled: true, Namespaces: []callercontext.Namespace{{MetaKey: callercontext.Internal, Fields: []callercontext.Field{{Name: "pat", Header: "Authorization"}}}}}}
	for _, test := range []struct {
		path, token string
		up          config.Upstream
	}{{"alpha", "Bearer AAA", bit}, {"beta", "Bearer BBB", bit}, {"sonar", "Bearer BBB", sonar}} {
		vs := config.VirtualServer{UpstreamMetadata: callercontext.Metadata{"bitbucket": {"pat": test.token}}}
		for i := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var meta json.RawMessage
				if i%2 == 0 {
					meta = json.RawMessage(`{"vmcp/internal":{"pat":"spoof"}}`)
				}
				target, err := prepareTarget(vs, test.up, meta, nil)
				if err != nil || len(target.meta) > 0 {
					t.Error("invalid target")
					return
				}
				ctx, cancel := target.bind(t.Context())
				defer cancel()
				result, err := rest.ExecuteOperation(ctx, srv.URL, test.path, json.RawMessage(`{}`), nil, test.up.TLS, restapi.Identity{}, nil)
				if err != nil || result.IsError() {
					t.Error("request failed", err)
				}
			}()
		}
	}
	wg.Wait()
}
