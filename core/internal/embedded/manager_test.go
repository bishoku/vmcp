package embedded

import (
	"context"
	"testing"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/snapshot"
)

func TestPoolScope(t *testing.T) {
	var a composite.Ticket
	a.Name = "account"
	a.Exposed = "customer"
	b := a
	b.Name = "overview"
	b.Exposed = "summary"
	if scope(a) != scope(b) {
		t.Fatal("equivalent sibling tools cannot share")
	}
	for _, change := range []func(*composite.Ticket){
		func(t *composite.Ticket) { t.Server = "other" },
		func(t *composite.Ticket) { t.Parent = "other" },
		func(t *composite.Ticket) { t.Tenant = "other" },
		func(t *composite.Ticket) { t.ServerEpoch = "other" },
		func(t *composite.Ticket) { t.ParentEpoch = "other" },
		func(t *composite.Ticket) { t.SettingsRevision++ },
		func(t *composite.Ticket) { t.AuthRequired = true },
		func(t *composite.Ticket) { t.Masking[0]++ },
		func(t *composite.Ticket) { t.Binding[0]++ },
		func(t *composite.Ticket) { t.SinceRevision++ },
	} {
		c := b
		change(&c)
		if scope(a) == scope(c) {
			t.Fatalf("unsafe scope %+v", c)
		}
	}
	a.GrantVersion = 1
	b.GrantVersion = 1
	if scope(a) == scope(b) {
		t.Fatal("distinct grants shared memory")
	}
}
func TestLegacyIsolationNeverSilentlyReused(t *testing.T) {
	m := &Manager{}
	if e, why := m.prepare(t.Context(), composite.Plan{Settings: plugins.Defaults()}); e != nil || why != "reuse_not_approved" {
		t.Fatal(why)
	}
}

// A withdrawal can arrive while an unrelated package is still compiling.
// Revoke sibling memory immediately without waiting for the background writer.
func TestSnapshotRevokesSharedGroupAndPendingPreparation(t *testing.T) {
	s := &snapshot.Syncer{}
	m := Attach(s, nil, 0)
	a := composite.Ticket{PublicationKey: composite.PublicationKey{Exposed: "a"}}
	b := a
	b.Exposed = "b"
	other := a
	other.Server = "other"
	shared, stop := context.WithCancel(t.Context())
	defer stop()
	g := &group{life: shared, cancel: stop}
	m.live[a] = &publication{g, "a"}
	m.live[b] = &publication{g, "b"}
	separate, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.live[other] = &publication{&group{life: separate, cancel: cancel}, "a"}
	pending, abort := context.WithCancel(t.Context())
	defer abort()
	m.preparing, m.abort = b, abort
	next := &config.Snapshot{}
	next.Publications.Active = map[composite.PublicationKey]composite.Plan{
		a.PublicationKey: {Ticket: a}, other.PublicationKey: {Ticket: other},
	}
	s.OnChange(next)
	if s.CompositeReady(a) || s.CompositeReady(b) || !s.CompositeReady(other) || pending.Err() == nil {
		t.Fatal("incorrect withdrawal boundary")
	}
}

func TestAuthorizationLossCancelsEveryScopeAndPreparation(t *testing.T) {
	s := &snapshot.Syncer{}
	m := Attach(s, nil, 0)
	prep, abort := context.WithCancel(t.Context())
	defer abort()
	m.abort = abort
	for _, server := range []string{"one", "two"} {
		ticket := composite.Ticket{PublicationKey: composite.PublicationKey{Server: server}}
		life, cancel := context.WithCancel(t.Context())
		defer cancel()
		m.live[ticket] = &publication{group: &group{life: life, cancel: cancel}}
	}
	s.OnAuthorizationLost()
	if prep.Err() == nil || len(m.wake) != 1 {
		t.Fatal("preparation or retirement left pending")
	}
	for ticket, p := range m.live {
		if s.CompositeReady(ticket) || p.life.Err() == nil {
			t.Fatal("stale scope survived", ticket.Server)
		}
	}
}
