// Package embedded reconciles the gateway's authorized snapshots with local
// WASM publications. Only the background writer loads artifacts or compiles.
package embedded

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/wasmhost"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
)

// Keep every authority and continuity field, including the full dependency
// digest. Independently granted tools must never share guest memory merely
// because their numeric grant versions happen to match.
func scope(t composite.Ticket) composite.Ticket {
	if t.GrantVersion == 0 {
		t.Name = ""
		t.Exposed = ""
	}
	return t
}

type publication struct {
	*group
	tool string
}
type group struct {
	engine *wasmhost.Embedded
	life   context.Context
	cancel context.CancelFunc
}

func (p *publication) Invoke(parent context.Context, input json.RawMessage, batch composite.Batch) (json.RawMessage, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	if p.life.Err() != nil {
		return nil, composite.ErrUnavailable
	}
	out, err := p.engine.Invoke(ctx, p.tool, input, batch)
	if p.life.Err() != nil || errors.Is(err, wasmpool.ErrClosed) {
		return nil, composite.ErrUnavailable
	}
	if errors.Is(err, wasmpool.ErrCapacity) {
		return nil, composite.ErrBusy
	}
	return out, err
}

type failure struct {
	reason   string
	revision int64
	retry    time.Time
}
type Manager struct {
	s         *snapshot.Syncer
	budget    *wasmpool.Budget
	minIdle   int
	library   wasmhost.Library
	wake      chan struct{}
	drained   chan struct{}
	closing   sync.WaitGroup
	mu        sync.RWMutex
	live      map[composite.Ticket]*publication
	failed    map[composite.Ticket]failure
	groups    map[composite.Ticket]*group
	preparing composite.Ticket
	abort     context.CancelFunc
}

// Attach before Syncer.Start. The snapshot callback only invalidates handles.
// Run owns group creation, retirement and readiness notifications.
func Attach(s *snapshot.Syncer, b *wasmpool.Budget, minIdle int) *Manager {
	m := &Manager{
		s: s, budget: b, minIdle: minIdle, wake: make(chan struct{}, 1), drained: make(chan struct{}, 1),
		live:   map[composite.Ticket]*publication{},
		failed: map[composite.Ticket]failure{},
		groups: map[composite.Ticket]*group{},
	}
	s.CompositeReady = func(t composite.Ticket) bool { return m.local(t) != nil }
	previousLost := s.OnAuthorizationLost
	s.OnAuthorizationLost = func() {
		m.invalidate(nil)
		if previousLost != nil {
			previousLost()
		}
	}
	previous := s.OnChange
	s.OnChange = func(next *config.Snapshot) {
		// Revoke immediately even if another package is still compiling. Closing
		// modules and draining host work must never block the snapshot publisher.
		m.invalidate(next)
		if previous != nil {
			previous(next)
		}
	}
	return m
}

func (m *Manager) invalidate(next *config.Snapshot) {
	m.mu.Lock()
	if m.abort != nil && !wanted(next, m.preparing) {
		m.abort()
	}
	for t, p := range m.live {
		if !wanted(next, t) {
			p.cancel()
		}
	}
	m.mu.Unlock()

	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func wanted(s *config.Snapshot, t composite.Ticket) bool {
	if s == nil {
		return false
	}
	p, ok := s.Publications.Active[t.PublicationKey]
	if !ok {
		p, ok = s.Publications.Pending[t.PublicationKey]
	}
	return ok && p.Ticket == t
}

func (m *Manager) local(t composite.Ticket) *publication {
	m.mu.RLock()
	p := m.live[t]
	m.mu.RUnlock()
	if p == nil || p.life.Err() != nil {
		return nil
	}
	return p
}

func (m *Manager) Lookup(t composite.Ticket) composite.Invoker {
	s := m.s.CompositeSnapshot()
	if s == nil {
		return nil
	}
	plan, ok := s.Publications.Active[t.PublicationKey]
	if !ok || plan.Ticket != t {
		return nil
	}
	if p := m.local(t); p != nil {
		return p
	}
	return nil
}

func (m *Manager) retire(s *config.Snapshot) {
	var old []*group
	refresh := false
	m.mu.Lock()
	// Mark the whole group first. A surviving sibling must not inherit
	// guest state from a withdrawn ticket, regardless of map iteration order.
	for t, p := range m.live {
		if !wanted(s, t) {
			p.cancel()
		}
	}
	for t, p := range m.live {
		if p.life.Err() != nil {
			delete(m.live, t)
			if wanted(s, t) {
				refresh = true
			}
			key := scope(t)
			if g := m.groups[key]; g == p.group {
				delete(m.groups, key)
				old = append(old, g)
			}
		}
	}
	for t := range m.failed {
		if !wanted(s, t) {
			delete(m.failed, t)
		}
	}
	m.mu.Unlock()
	if refresh {
		m.s.CompositeReadinessChanged()
	}
	// Never wait for a slow host callback on the sole preparation loop.
	// Retire synchronously so replacement probes can use idle capacity.
	for _, p := range old {
		p.engine.Retire()
		remaining := p.engine.Stats()
		m.closing.Go(func() {
			defer lifecycle.Guard(p.life, "embedded pool retirement")
			if err := p.engine.Close(); err != nil && m.s.Log != nil {
				m.s.Log.Error("could not close retired WASM runtime")
			}
			// Idle reservations were already returned before reconciliation.
			if remaining.Active == 0 && remaining.Creating == 0 {
				return
			}
			select {
			case m.drained <- struct{}{}:
			default:
			}
		})
	}
}

func (m *Manager) Run(ctx context.Context) {
	defer m.closing.Wait()
	defer m.retire(nil)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		case <-m.drained:
			// A borrowed reservation may now be free. Retry only capacity failures.
			m.mu.Lock()
			for t, f := range m.failed {
				if f.reason == "capacity" {
					delete(m.failed, t)
				}
			}
			m.mu.Unlock()
		}
		// Release withdrawn groups even while authorization is catching up.
		s := m.s.Snapshot()
		m.retire(s)
		if s != nil && m.s.CompositeSnapshot() == s {
			m.reconcile(ctx, s)
		}
	}
}

func (m *Manager) reconcile(ctx context.Context, s *config.Snapshot) {
	// A reset probe runs without tool or caller context. Within this snapshot
	// pass its failure applies to every eligible sibling with the same bytes
	// and memory ceiling. Avoid reading and compiling a broken package per alias.
	type probeKey struct {
		digest string
		memory int
	}
	rejected := map[probeKey]failure{}

	// Coalesce readiness rebuilds. Never issue a snapshot reload per tool.
	changed := false
	flush := time.Now().Add(time.Second)
	defer func() {
		if changed {
			m.s.CompositeReadinessChanged()
		}
	}()
	for _, plans := range []map[composite.PublicationKey]composite.Plan{s.Publications.Pending, s.Publications.Active} {
		for _, plan := range plans {
			if ctx.Err() != nil || m.s.CompositeSnapshot() != s {
				return
			}
			if changed && time.Now().After(flush) {
				m.s.CompositeReadinessChanged()
				changed = false
				flush = time.Now().Add(time.Second)
			}
			t := plan.Ticket
			m.mu.RLock()
			f := m.failed[t]
			exists := m.live[t] != nil
			m.mu.RUnlock()
			if exists || (time.Now().Before(f.retry) && (f.reason != "artifact" || f.revision == s.Revision)) {
				continue
			}
			m.mu.Lock()
			if m.s.CompositeSnapshot() != s {
				m.mu.Unlock()
				return
			}
			if g := m.groups[scope(t)]; g != nil {
				if g.life.Err() == nil && g.engine.HasTool(t.Name) {
					m.live[t] = &publication{g, t.Name}
					delete(m.failed, t)
					changed = true
				}
				m.mu.Unlock()
				continue
			}
			key := probeKey{t.Digest, plan.Settings.MemoryMiB}
			if failed, ok := rejected[key]; ok && reuseApproved(plan.Settings) {
				m.failed[t] = failed
				m.mu.Unlock()
				continue
			}
			prep, cancel := context.WithTimeout(ctx, 15*time.Second)
			m.preparing, m.abort = t, cancel
			m.mu.Unlock()
			engine, reason := m.prepare(prep, plan)
			m.mu.Lock()
			interrupted := errors.Is(prep.Err(), context.Canceled)
			cancel()
			m.abort = nil
			// Recheck after I/O under the same lock used by the revocation hook.
			// A late result must not resurrect a removed or replaced ticket.
			if interrupted || ctx.Err() != nil || !wanted(m.s.CompositeSnapshot(), t) {
				m.mu.Unlock()
				if engine != nil {
					_ = engine.Close()
				}
				return
			}
			if engine == nil {
				delay := time.Minute
				if reason == "capacity" {
					delay = 5 * time.Second
				}
				m.failed[t] = failure{reason, s.Revision, time.Now().Add(delay)}
				if reason == "reset" {
					rejected[key] = m.failed[t]
				}
			} else {
				delete(m.failed, t)
				life, stop := context.WithCancel(ctx)
				g := &group{engine, life, stop}
				m.groups[scope(t)] = g
				m.live[t] = &publication{g, t.Name}
				changed = true
			}
			m.mu.Unlock()
		}
	}
}

func reuseApproved(s plugins.Settings) bool {
	return s.Mode == "pooled" && s.AcceptSharedState && s.Pool != nil
}

func (m *Manager) prepare(ctx context.Context, p composite.Plan) (*wasmhost.Embedded, string) {
	s := p.Settings
	// Never silently reuse a legacy isolated publication's request memory.
	if !reuseApproved(s) {
		return nil, "reuse_not_approved"
	}
	memory := uint64(s.MemoryMiB) << 20
	cfg := wasmpool.Config{MinIdle: m.minIdle, InstanceBytes: memory, RetainBytes: memory,
		IdleTimeout: time.Duration(s.Pool.IdleSeconds) * time.Second, Lifetime: time.Duration(s.Pool.LifetimeSeconds) * time.Second,
		MaxUses: uint64(s.Pool.Uses), InitTimeout: 3 * time.Second, ResetTimeout: 100 * time.Millisecond}
	limits := wasmhost.Limits{Calls: s.Calls, Bytes: s.Bytes, Timeout: time.Duration(s.TimeoutMS) * time.Millisecond}
	reason := "package"
	engine, err := m.library.Prepare(ctx, p.PluginID, p.Digest, p.Name, func(ctx context.Context) ([]byte, error) {
		raw, err := store.CompositeArtifact(ctx, m.s.Pool, p)
		if err != nil {
			reason = "artifact"
		}
		return raw, err
	}, limits, cfg, m.budget)
	if err == nil {
		return engine, ""
	}
	switch {
	case ctx.Err() != nil:
		return nil, "timeout"
	case errors.Is(err, wasmpool.ErrCapacity):
		return nil, "capacity"
	case errors.Is(err, wasmpool.ErrReset):
		return nil, "reset"
	}
	return nil, reason
}

type Status struct {
	Configured bool           `json:"configured"`
	Ready      int            `json:"readyPublications"`
	Pending    int            `json:"pendingPublications"`
	Invalid    int            `json:"invalidTools"`
	Reasons    map[string]int `json:"pendingReasons"`
}

func Report(s *snapshot.Syncer, m *Manager) Status {
	st := Status{Configured: m != nil, Reasons: map[string]int{}}
	snap := s.Snapshot()
	if snap == nil {
		return st
	}
	st.Invalid = len(snap.Publications.Invalid)
	for _, plans := range []map[composite.PublicationKey]composite.Plan{snap.Publications.Active, snap.Publications.Pending} {
		for _, p := range plans {
			reason := "disabled"
			if m != nil {
				if m.s.CompositeSnapshot() != snap {
					st.Pending++
					st.Reasons["snapshot"]++
					continue
				}
				if m.Lookup(p.Ticket) != nil {
					st.Ready++
					continue
				}
				m.mu.RLock()
				reason = m.failed[p.Ticket].reason
				m.mu.RUnlock()
				if reason == "" {
					reason = "preparing"
				}
			}
			st.Pending++
			st.Reasons[reason]++
		}
	}
	return st
}
