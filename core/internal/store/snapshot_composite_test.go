package store

import (
	"testing"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/restapi"
)

func TestRuntimeBindingIdentity(t *testing.T) {
	makeCandidate := func() *candidate {
		deps := map[string]composite.Dependency{}
		for _, name := range []string{"orders", "payments"} {
			deps[name] = composite.Dependency{
				OperationKey: composite.OperationKey{Target: "provider", Name: name},
				Epoch:        "epoch", Version: 1, SecurityRevision: 2,
				Quota:    composite.Quota{Concurrent: 2, PerMinute: 100},
				Prepared: &restapi.PreparedDependency{},
			}
		}
		return &candidate{scope: "tenant", plan: composite.Plan{Revision: 10, Settings: plugins.Defaults(), Dependencies: deps}}
	}
	digest := func(c *candidate) [32]byte {
		t.Helper()
		d, err := c.bindingDigest()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	original := digest(makeCandidate())
	next := makeCandidate()
	next.plan.Revision++
	d := next.plan.Dependencies["orders"]
	d.Quota.Concurrent++
	next.plan.Dependencies["orders"] = d
	if digest(next) != original {
		t.Fatal("gateway revision, quota or new prepared pointers changed runtime identity")
	}
	for name, change := range map[string]func(*composite.Dependency){
		"target":            func(d *composite.Dependency) { d.Target = "other" },
		"operation":         func(d *composite.Dependency) { d.Name = "other" },
		"ownership":         func(d *composite.Dependency) { d.Epoch = "other" },
		"provider version":  func(d *composite.Dependency) { d.Version++ },
		"security revision": func(d *composite.Dependency) { d.SecurityRevision++ },
		"contract":          func(d *composite.Dependency) { d.Prepared.Contract.Public[0]++ },
	} {
		t.Run(name, func(t *testing.T) {
			c := makeCandidate()
			d := c.plan.Dependencies["orders"]
			change(&d)
			c.plan.Dependencies["orders"] = d
			if digest(c) == original {
				t.Fatal("changed dependency retained runtime identity")
			}
		})
	}
	swapped := makeCandidate()
	deps := swapped.plan.Dependencies
	deps["orders"], deps["payments"] = deps["payments"], deps["orders"]
	if digest(swapped) == original {
		t.Fatal("logical names were not bound to their respective targets")
	}
}
