package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/invocation"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

func TestRESTSnapshotReuseInvalidation(t *testing.T) {
	ctx := context.Background()
	db := testdb.New(t)
	if err := Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	st := Store{Pool: pool, Box: box}
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, Operations: []restapi.Operation{{Name: "get", Enabled: true, Method: "GET", Path: "/items"}}}
	in := UpstreamInput{Kind: "rest", Name: "REST", URL: "https://example.com", Transport: "streamable_http", Enabled: true, REST: &cfg}
	save := func() {
		t.Helper()
		if err := st.Do(ctx, func(tx *Tx) error { _, _, err := tx.PutUpstream(ctx, "rest", in, nil, false); return err }); err != nil {
			t.Fatal(err)
		}
	}
	load := func(prev *config.Snapshot) *config.Snapshot {
		t.Helper()
		s, err := LoadSnapshotWithPrevious(ctx, pool, box, prev)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	save()
	first := load(nil)
	var id string
	for key := range first.Upstreams {
		id = key
	}
	same := load(first)
	if same.Upstreams[id].REST != first.Upstreams[id].REST {
		t.Fatal("unchanged schemas recompiled")
	}
	// Policy changes must take effect even when the REST source is identical.
	if err := st.Do(ctx, func(tx *Tx) error {
		settings, err := tx.InvocationSecurity(ctx)
		if err != nil {
			return err
		}
		settings.Upstreams[id] = invocation.UpstreamPolicy{Rule: invocation.Rule{Retry: "never"}, Tools: map[string]invocation.Rule{"get": {Retry: "once"}}}
		return tx.SaveInvocationSecurity(ctx, settings)
	}); err != nil {
		t.Fatal(err)
	}
	same = load(first)
	oldPlan, err := first.InvocationPlan(id, "get")
	if err != nil || oldPlan.Rule.Retry != "" {
		t.Fatal("original policy mutated", err)
	}
	current, err := same.InvocationPlan(id, "get")
	if err != nil || current.Rule.Retry != "once" || same.Upstreams[id].REST != first.Upstreams[id].REST {
		t.Fatal("policy refresh coupled to REST schema reuse", err)
	}
	fallback, err := same.InvocationPlan(id, "other")
	if err != nil || fallback.Rule.Retry != "never" {
		t.Fatal("upstream default lost", err)
	}
	in.Name = "Renamed"
	save()
	same = load(same)
	if same.Upstreams[id].REST != first.Upstreams[id].REST {
		t.Fatal("metadata invalidated schemas")
	}
	beforeContext := same
	in.CallerContext = &callercontext.Config{Enabled: true, Namespaces: []callercontext.Namespace{{MetaKey: "bank/context", Fields: []callercontext.Field{{Name: "token", Header: "X-Token"}}}}}
	save()
	same = load(beforeContext)
	if same.Upstreams[id].CallerContext == nil || same.Upstreams[id].CallerContext.Namespaces[0].MetaKey != "bank/context" {
		t.Fatal("context missing from runtime snapshot")
	}
	if same.Revision <= beforeContext.Revision {
		t.Fatal("context update did not publish a revision")
	}
	if same.Upstreams[id].Fingerprint() == beforeContext.Upstreams[id].Fingerprint() {
		t.Fatal("context update did not invalidate upstream fingerprint")
	}
	beforeHeaders := same
	in.RequestHeaderMappings = []callercontext.HeaderMapping{{Source: "X-Source", Target: "X-Target"}}
	save()
	same = load(beforeHeaders)
	if len(same.Upstreams[id].RequestHeaderMappings) != 1 || same.Revision <= beforeHeaders.Revision || same.Upstreams[id].Fingerprint() == beforeHeaders.Upstreams[id].Fingerprint() {
		t.Fatal("header mappings not published in snapshot")
	}
	beforeProjection := same
	cfg.Operations[0].ResponseSchema = json.RawMessage(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"integer"},"private":{"type":"string"}}}}}}`)
	cfg.Operations[0].ResponseFieldPaths = [][]string{{"items", "id"}}
	save()
	same = load(beforeProjection)
	if same.Upstreams[id].REST == beforeProjection.Upstreams[id].REST || !reflect.DeepEqual(same.Upstreams[id].REST.Config.Operations[0].ResponseFieldPaths, cfg.Operations[0].ResponseFieldPaths) {
		t.Fatal("nested response projection missing or stale in runtime snapshot")
	}

	beforeParameters := same
	hidden := false
	cfg.Operations[0].Parameters = []restapi.Parameter{{Name: "type", In: "query", ExposeToMCP: &hidden, DefaultValue: json.RawMessage(`1`), Schema: json.RawMessage(`{"type":"integer"}`)}}
	save()
	same = load(beforeParameters)
	if same.Upstreams[id].REST == beforeParameters.Upstreams[id].REST {
		t.Fatal("parameter defaults did not invalidate compiled snapshot")
	}
	req, err := same.Upstreams[id].REST.Build(in.URL, "get", json.RawMessage(`{}`), nil, restapi.Identity{})
	if err != nil || req.URL.Query().Get("type") != "1" {
		t.Fatal("fixed parameter lost in snapshot", err)
	}
	for _, change := range []func(){func() { in.URL = "https://other.example.com" }, func() { in.Headers = map[string]string{"X-Key": "changed"} }, func() { cfg.Operations[0].Path = "/changed" }, func() { cfg.Auth = restapi.Auth{Type: "bearer", Token: "new-secret"} }} {
		before := same
		change()
		save()
		same = load(before)
		if same.Upstreams[id].REST == before.Upstreams[id].REST {
			t.Fatal("changed REST input reused stale schemas")
		}
	}
	if first.Upstreams[id].REST.Config.Operations[0].Path != "/items" {
		t.Fatal("previous snapshot mutated")
	}
	in.Enabled = false
	save()
	disabled := load(same)
	if len(disabled.Upstreams) != 0 {
		t.Fatal("disabled upstream retained")
	}
	in.Enabled = true
	save()
	if _, err := pool.Exec(ctx, `UPDATE upstreams SET encrypted_rest_config=decode('0102','hex') WHERE slug='rest'`); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshotWithPrevious(ctx, pool, box, same); err == nil {
		t.Fatal("reuse bypassed authenticated decryption")
	}
}

func BenchmarkUnchangedREST(b *testing.B) {
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, TimeoutSeconds: 5}
	for i := range 100 {
		cfg.Operations = append(cfg.Operations, restapi.Operation{Name: fmt.Sprintf("read%d", i), Enabled: true, Method: "GET", Path: "/items"})
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		b.Fatal(err)
	}
	raw := string(data)
	base := config.Upstream{ID: "id", URL: "https://example.com", Tenant: "tenant"}
	old := base
	if err := prepareREST(&old, raw, nil); err != nil {
		b.Fatal(err)
	}
	previous := &config.Snapshot{Upstreams: map[string]config.Upstream{base.ID: old}}
	b.ReportAllocs()
	for b.Loop() {
		next := base
		if err := prepareREST(&next, raw, previous); err != nil || next.REST != old.REST {
			b.Fatal("reuse failed", err)
		}
	}
}
