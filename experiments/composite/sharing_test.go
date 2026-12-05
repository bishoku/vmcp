package composite

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/bishoku/vmcp/experiments/composite/contract"
)

func TestSharedCodePrivateInstances(t *testing.T) {
	p := probe(t)
	p.SourceCheck = contract.StatelessProfile
	cfg := PilotLimits()
	cfg.Hosts = 6
	cfg.LinearMiB = 512
	cfg.Active = 2
	w, err := NewWorker(cfg)
	if err != nil {
		t.Fatal(err)
	}
	o := options()
	o.MaxInstances = 1
	ctx := t.Context()
	pubs := make([]*Publication, 2)
	var wg sync.WaitGroup
	for i := range pubs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pub, err := w.Open(ctx, p, limits(), &o)
			if err != nil {
				t.Error(err)
				return
			}
			pubs[i] = pub
		}()
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	a, b := pubs[0], pubs[1]
	defer a.Close()
	defer b.Close()
	if len(w.modules) != 1 || a.host.moduleCode != b.host.moduleCode || a.host.pool == b.host.pool {
		t.Fatal("expected shared code and private pools")
	}
	check := func(pub *Publication, in, want string) {
		t.Helper()
		out, err := pub.Run(ctx, json.RawMessage(in), mock(true))
		if err != nil || string(out) != want {
			t.Fatalf("%s: %s %v", in, out, err)
		}
	}
	check(a, `"write-A"`, "0")
	check(b, `"read-B"`, `"read-B"`)
	// A trap closes only its own instance.
	if _, err := a.Run(ctx, []byte(`"memory"`), mock(true)); err == nil {
		t.Fatal("expected memory trap")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	check(b, `"ok"`, "0")
	if len(w.modules) != 1 {
		t.Fatal("premature eviction")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if len(w.modules) != 0 || w.reserved != 0 {
		t.Fatal("last reference retained")
	}
}
func TestSharedCodeRechecksPublication(t *testing.T) {
	p := example(t)
	cfg := PilotLimits()
	cfg.Hosts = 6
	cfg.LinearMiB = 512
	w, _ := NewWorker(cfg)
	o := options()
	o.MaxInstances = 1
	ctx := t.Context()
	a, err := w.Open(ctx, p, limits(), &o)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, change := range []func(*contract.Package){
		func(p *contract.Package) { p.SourceCheck = "" },
		func(p *contract.Package) { p.Manifest.ABI = "unknown" },
		func(p *contract.Package) { p.Manifest.Dependencies = []string{"a", "a"} },
	} {
		bad := p
		change(&bad)
		if _, err := w.Open(ctx, bad, limits(), &o); err == nil {
			t.Fatal("cache bypassed publication validation")
		}
	}
	restricted := p
	if p.Manifest.ABI == "c1" {
		restricted.Manifest.Tools = append([]contract.Tool(nil), p.Manifest.Tools...)
		restricted.Manifest.Tools[0].Dependencies = []string{"other"}
	} else {
		restricted.Manifest.Dependencies = []string{"other"}
	}
	b, err := w.Open(ctx, restricted, limits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.host.moduleCode != b.host.moduleCode {
		t.Fatal("mode or dependencies prevented sharing")
	}
	if _, err := b.Run(ctx, input, func(context.Context, contract.Call) (json.RawMessage, error) {
		t.Fatal("inherited another publication's dependency")
		return nil, nil
	}); err == nil {
		t.Fatal("expected denial")
	}
	l := limits()
	l.MemoryMiB = 32
	smaller, err := w.Open(ctx, p, l, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer smaller.Close()
	if smaller.host.moduleCode == a.host.moduleCode {
		t.Fatal("shared incompatible page limit")
	}
	// An inert custom section changes the actual binary without changing
	// the package name or version. Never use either label as a cache key.
	changed := p
	changed.WASM = append(append([]byte(nil), p.WASM...), 0, 3, 1, 'x', 0)
	different, err := w.Open(ctx, changed, limits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer different.Close()
	if different.host.moduleCode == a.host.moduleCode {
		t.Fatal("shared different binaries")
	}
	if _, err := a.Run(ctx, input, mock(true)); err != nil {
		t.Fatal(err)
	}
}

func TestSharedCodeMultipleTools(t *testing.T) {
	p := example(t)
	if p.Manifest.ABI != "c1" {
		t.Skip("legacy fixture")
	}
	cfg := PilotLimits()
	cfg.Hosts = 4
	cfg.LinearMiB = 512
	w, err := NewWorker(cfg)
	if err != nil {
		t.Fatal(err)
	}
	o := options()
	o.MaxInstances = 1
	ctx := t.Context()
	a, err := w.Open(ctx, p, limits(), &o)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	p.SelectedTool = "account"
	b, err := w.Open(ctx, p, limits(), &o)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.host.moduleCode != b.host.moduleCode || a.host.pool == b.host.pool || b.host.allowed["risk"] {
		t.Fatal("code sharing or tool isolation failed")
	}
	isolated, err := w.Open(ctx, p, limits(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer isolated.Close()
	if isolated.host.moduleCode != a.host.moduleCode || isolated.host.pool != nil {
		t.Fatal("isolated publication did not share only code")
	}
	for _, tc := range []struct {
		pub  *Publication
		want string
	}{{a, `{"orders":2,"overdue":7,"risk":"high"}`}, {b, `{"account":"B"}`}, {isolated, `{"account":"B"}`}} {
		got, err := tc.pub.Run(ctx, input, mock(true))
		if err != nil || string(got) != tc.want {
			t.Fatalf("got %s err %v", got, err)
		}
	}
	p.SelectedTool = ""
	if _, err := w.Open(ctx, p, limits(), &o); err == nil {
		t.Fatal("implicit tool selection")
	}
	p.Manifest.Tools = append([]contract.Tool(nil), p.Manifest.Tools...)
	p.Manifest.Tools[1].Name = "missing"
	p.SelectedTool = "missing"
	if _, err := w.Open(ctx, p, limits(), &o); err == nil {
		t.Fatal("shared code bypassed export verification")
	}
}
