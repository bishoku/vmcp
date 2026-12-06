package invocation

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func planSettings() Settings {
	return Settings{
		Services: map[string]Service{"approve": {Token: "private-shared"}},
		Upstreams: map[string]UpstreamPolicy{
			"a": {Rule: Rule{Identity: &IdentityPolicy{Source: "caller_context", Service: "identity"}, ApprovalServices: []string{"approve"}, ShareFields: []string{"id", "other"}},
				Services: map[string]Service{"identity": {Token: "private-a"}},
				Tools:    map[string]Rule{"read": {ApprovalServices: []string{"identity", "approve"}, ShareFields: []string{"id"}}}},
			"b": {Rule: Rule{Identity: &IdentityPolicy{Source: "caller_context", Service: "identity"}}, Services: map[string]Service{"identity": {Token: "private-b"}}},
		}}
}

func TestPlansScopeOrderAndDisclosure(t *testing.T) {
	s := planSettings()
	plans, err := s.CompilePlans()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ up, tool string }{{"a", "read"}, {"a", "other"}, {"a", ""}, {"b", "read"}, {"unconfigured", "read"}} {
		got := plans.Lookup(tc.up, tc.tool)
		want, err := s.Effective(tc.up, tc.tool)
		if err != nil || !reflect.DeepEqual(got.Rule, want) {
			t.Fatalf("effective policy mismatch for %+v", tc)
		}
	}
	p := plans.Lookup("a", "read")
	if len(p.Steps) != 2 || p.Steps[0].Name != "identity" || p.Steps[1].Name != "approve" {
		t.Fatal("identity must be first and run only once per phase")
	}
	if p.Steps[0].service.Token != "private-a" || p.Steps[1].service.Token != "private-shared" || plans.Lookup("b", "read").Steps[0].service.Token != "private-b" {
		t.Fatal("service scope changed")
	}
	if raw, err := json.Marshal(p); err != nil || strings.Contains(string(raw), "private-") {
		t.Fatal("plan exposed service configuration")
	}
	for _, phase := range []string{"check", "consume"} {
		req := Request{Phase: phase, CallerContext: map[string]string{"session": "private"}}
		verify := p.Steps[0].request(req)
		approve := p.Steps[1].request(req)
		if !verify.Requirements.Approval || verify.CallerContext["session"] != "private" || !approve.Requirements.Approval || approve.CallerContext != nil {
			t.Fatalf("wrong disclosure in %s", phase)
		}
		if plans.Lookup("a", "other").Steps[0].request(req).Requirements.Approval {
			t.Fatal("tool approval escaped its scope")
		}
	}
}

func TestPlansRejectUnresolvedDependencies(t *testing.T) {
	s := planSettings()
	delete(s.Services, "approve")
	if p, err := s.CompilePlans(); err == nil || p != nil {
		t.Fatal("missing dependency accepted")
	}
	s = planSettings()
	s.Upstreams["a"].Tools["read"] = Rule{Identity: &IdentityPolicy{Source: "oauth_subject"}}
	if p, err := s.CompilePlans(); err == nil || p != nil {
		t.Fatal("incompatible identity override accepted")
	}
}

func BenchmarkInvocationPolicy(b *testing.B) {
	s := planSettings()
	plans, err := s.CompilePlans()
	if err != nil {
		b.Fatal(err)
	}
	b.Run("merge", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := s.Effective("a", "read"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("snapshot", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if len(plans.Lookup("a", "read").Steps) != 2 {
				b.Fatal("missing steps")
			}
		}
	})
}
