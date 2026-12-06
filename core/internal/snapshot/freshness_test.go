package snapshot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
)

func TestAuthorizationFreshness(t *testing.T) {
	start := time.Now()
	now := start
	rev := int64(1)
	var queryErr, loadErr error
	loads := 0
	s := &Syncer{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), MaxAuthorizationAge: 30 * time.Second,
		now:      func() time.Time { return now },
		revision: func(context.Context) (int64, error) { return rev, queryErr },
		load: func(context.Context) (*config.Snapshot, error) {
			loads++
			return &config.Snapshot{Revision: rev}, loadErr
		},
	}
	if s.Ready() {
		t.Fatal("empty syncer is ready")
	}
	original := &config.Snapshot{Revision: 1}
	s.current.Store(&state{snapshot: original, confirmedAt: start, observedRevision: 1})
	now = start.Add(20 * time.Second)
	s.refresh(context.Background())
	if !s.current.Load().confirmedAt.Equal(now) || loads != 0 {
		t.Fatal("unchanged revision did not renew without load")
	}
	confirmed := now
	rev = 2
	loadErr = errors.New("decryption failure secret must not appear in status")
	now = confirmed.Add(29 * time.Second)
	s.refresh(context.Background())
	if !s.Ready() || s.Snapshot() != original || s.Status().ObservedRevision != 2 {
		t.Fatal("failed load changed snapshot or observation")
	}
	if !s.current.Load().confirmedAt.Equal(confirmed) {
		t.Fatal("failed load renewed freshness")
	}
	now = confirmed.Add(30 * time.Second)
	if snap, err := s.AuthorizedSnapshot(); snap != nil || !errors.Is(err, ErrAuthorizationStale) {
		t.Fatal("stale authorization accepted")
	}
	// A rollback to the old revision after observing a newer one must not renew.
	rev = 1
	s.refresh(context.Background())
	if s.Ready() {
		t.Fatal("revision rollback renewed stale authorization")
	}
	rev = 2
	loadErr = nil
	s.refresh(context.Background())
	if !s.Ready() || s.Snapshot().Revision != 2 {
		t.Fatal("recovery failed")
	}
	confirmed = now
	queryErr = errors.New("database unavailable")
	now = now.Add(31 * time.Second)
	s.refresh(context.Background())
	if s.Ready() || !s.current.Load().confirmedAt.Equal(confirmed) {
		t.Fatal("DB outage preserved authorization")
	}
}

func TestSlowConfirmationDoesNotExtendWindow(t *testing.T) {
	start := time.Now()
	now := start
	s := &Syncer{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), MaxAuthorizationAge: time.Second, now: func() time.Time { return now }}
	s.current.Store(&state{snapshot: &config.Snapshot{Revision: 1}, confirmedAt: start, observedRevision: 1})
	s.revision = func(context.Context) (int64, error) { now = now.Add(2 * time.Second); return 1, nil }
	s.refresh(context.Background())
	if s.Ready() {
		t.Fatal("slow query granted a new window after completion")
	}
	if (&Syncer{}).maxAge() != 30*time.Second {
		t.Fatal("zero config disabled default bound")
	}
}

func TestReadinessReloadAtSameRevision(t *testing.T) {
	loads := 0
	s := &Syncer{Log: slog.Default(), wake: make(chan struct{}, 1), revision: func(context.Context) (int64, error) { return 7, nil },
		load: func(context.Context) (*config.Snapshot, error) { loads++; return &config.Snapshot{Revision: 7}, nil }}
	s.refresh(t.Context())
	first := s.Snapshot()
	s.CompositeReadinessChanged()
	s.CompositeReadinessChanged()
	if len(s.wake) != 1 {
		t.Fatal("missing wakeup")
	}
	s.refresh(t.Context())
	s.refresh(t.Context())
	if loads != 2 || s.Snapshot() == first {
		t.Fatal("expected one rebuild for coalesced readiness changes")
	}
}

func TestCompositeExpiryDoesNotWaitForRefresh(t *testing.T) {
	lost := make(chan struct{}, 2)
	s := &Syncer{MaxAuthorizationAge: 100 * time.Millisecond, OnAuthorizationLost: func() { lost <- struct{}{} }}
	defer s.stopExpiry()
	if !s.confirm(t.Context(), &state{snapshot: &config.Snapshot{}, confirmedAt: time.Now()}) {
		t.Fatal("initial confirmation failed")
	}
	select {
	case <-lost:
	case <-time.After(2 * time.Second):
		t.Fatal("expiry depended on refresh progress")
	}
	if s.Ready() {
		t.Fatal("expired snapshot ready")
	}
	s.expire()
	if len(lost) != 0 {
		t.Fatal("repeated invalidation")
	}
}

func TestCompositeConfirmationGapAndRecovery(t *testing.T) {
	now := time.Now()
	lost := 0
	s := &Syncer{now: func() time.Time { return now }, MaxAuthorizationAge: time.Hour, OnAuthorizationLost: func() { lost++ }, wake: make(chan struct{}, 1)}
	defer s.stopExpiry()
	snap := &config.Snapshot{Revision: 1}
	snap.Publications.Active = map[composite.PublicationKey]composite.Plan{{}: {}}
	confirm := func(snapshot *config.Snapshot) bool {
		return s.confirm(t.Context(), &state{snapshot: snapshot, confirmedAt: now, observedRevision: snapshot.Revision})
	}
	if !confirm(snap) {
		t.Fatal("initial confirmation failed")
	}
	now = now.Add(40 * time.Minute)
	if !confirm(snap) {
		t.Fatal("renewal failed")
	}
	now = now.Add(25 * time.Minute)
	s.expire()
	if lost != 0 {
		t.Fatal("old timer canceled renewed authorization")
	}
	now = now.Add(time.Hour)
	if confirm(snap) || lost != 1 || s.Ready() || len(s.wake) != 1 {
		t.Fatal("late confirmation revived retired publications")
	}
	if !confirm(&config.Snapshot{Revision: 1}) || !s.Ready() {
		t.Fatal("same revision could not recover")
	}
	now = now.Add(time.Hour)
	s.expire()
	if lost != 2 {
		t.Fatal("expiry not armed after recovery")
	}
}

func TestCompositeFailedNewRevisionInterruptsBeforeExpiry(t *testing.T) {
	lost := 0
	s := &Syncer{Log: slog.Default(), OnAuthorizationLost: func() { lost++ }, revision: func(context.Context) (int64, error) { return 2, nil }, load: func(context.Context) (*config.Snapshot, error) { return nil, errors.New("blocked reload") }}
	s.current.Store(&state{snapshot: &config.Snapshot{Revision: 1}, confirmedAt: time.Now(), observedRevision: 1})
	s.refresh(t.Context())
	s.refresh(t.Context())
	if lost != 1 || !s.Ready() || s.Status().ObservedRevision != 2 {
		t.Fatal("failed newer revision must interrupt composite work once while preserving the ordinary freshness policy")
	}
}

func TestCompositePausesDuringNewRevisionLoad(t *testing.T) {
	s := &Syncer{Log: slog.Default(), revision: func(context.Context) (int64, error) { return 2, nil }}
	s.current.Store(&state{snapshot: &config.Snapshot{Revision: 1}, confirmedAt: time.Now(), observedRevision: 1})
	s.load = func(context.Context) (*config.Snapshot, error) {
		if s.CompositeSnapshot() != nil || !s.Ready() || s.Status().ObservedRevision != 2 {
			t.Fatal("revision gap was not fenced independently of ordinary calls")
		}
		return &config.Snapshot{Revision: 2}, nil
	}
	s.refresh(t.Context())
	if next := s.CompositeSnapshot(); next == nil || next.Revision != 2 {
		t.Fatal("new snapshot not available")
	}
}

func TestCompositeRenewalUsesExistingRevisionRead(t *testing.T) {
	now := time.Now()
	reads, lost := 0, 0
	s := &Syncer{now: func() time.Time { return now }, MaxAuthorizationAge: time.Hour, OnAuthorizationLost: func() { lost++ },
		revision: func(context.Context) (int64, error) { reads++; return 7, nil },
		load: func(context.Context) (*config.Snapshot, error) {
			t.Fatal("unchanged revision reloaded")
			return nil, nil
		}}
	defer s.stopExpiry()
	initial := &state{snapshot: &config.Snapshot{Revision: 7}, confirmedAt: now.Add(-time.Hour), observedRevision: 7}
	if !s.confirm(t.Context(), initial) || s.Ready() {
		t.Fatal("slow startup must allow recovery without admitting stale calls")
	}
	for range 4 {
		s.refresh(t.Context())
		for range 100 {
			if s.CompositeSnapshot() != initial.snapshot {
				t.Fatal("fresh snapshot unavailable")
			}
		}
		now = now.Add(20 * time.Minute)
	}
	if reads != 4 || lost != 1 {
		t.Fatal(reads, lost)
	}
}

func TestLocalReadinessRequiresConfirmedRevision(t *testing.T) {
	now := time.Now()
	rev := int64(7)
	var failure error
	reads, loads, changes := 0, 0, 0
	key := composite.PublicationKey{Exposed: "public"}
	ticket := composite.Ticket{PublicationKey: key, ToolKey: composite.ToolKey{Parent: "up", Name: "private"}}
	base := &config.Snapshot{Revision: rev, Upstreams: map[string]config.Upstream{"up": {Kind: "composite_rest"}},
		VirtualServers: map[string]config.VirtualServer{"v": {Tools: []config.VirtualTool{{UpstreamID: "up", UpstreamName: "private"}}}},
		Publications:   composite.Catalog{Pending: map[composite.PublicationKey]composite.Plan{key: {Ticket: ticket}}}}
	base.VirtualServers["v"].Tools[0].Tool.Name = "public"
	initial := base.PrepareCatalogs(nil)
	s := &Syncer{Log: slog.Default(), now: func() time.Time { return now },
		revision: func(context.Context) (int64, error) { reads++; return rev, failure },
		load: func(context.Context) (*config.Snapshot, error) {
			loads++
			return nil, errors.New("new revision unavailable")
		},
		CompositeReady: func(got composite.Ticket) bool { return got == ticket },
		OnChange:       func(*config.Snapshot) { changes++ }}
	s.current.Store(&state{snapshot: initial, observedRevision: rev, confirmedAt: now})
	s.CompositeReadinessChanged()
	now = now.Add(time.Second)
	failure = errors.New("offline")
	s.refresh(t.Context())
	if s.Snapshot() != initial || s.current.Load().confirmedAt.Equal(now) || changes != 0 {
		t.Fatal("unconfirmed readiness published")
	}
	failure = nil
	s.refresh(t.Context())
	if reads != 2 || loads != 0 || changes != 1 || len(s.Snapshot().Publications.Active) != 1 || len(initial.Publications.Active) != 0 {
		t.Fatal("expected one immutable local publication after confirmation")
	}
	rev++
	s.CompositeReadinessChanged()
	s.refresh(t.Context())
	if loads != 1 || changes != 1 || s.CompositeSnapshot() != nil {
		t.Fatal("local readiness crossed the revision fence")
	}
}
