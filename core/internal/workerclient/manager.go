// Package workerclient manages a dedicated worker for one gateway. All SQL,
// package transfer and readiness probes run outside the invocation path.
package workerclient

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

type lease struct {
	remote *workerwire.Remote
	until  time.Time
}
type Manager struct {
	client *workerwire.Client
	syncer *snapshot.Syncer
	wake   chan struct{}
	mu     sync.RWMutex
	live   map[composite.Ticket]lease
	retry  map[composite.Ticket]time.Time
}

// Attach before starting the syncer. Its readiness callback must never wait on
// network I/O, including a slow prepare or a publication being drained.
func Attach(s *snapshot.Syncer, c *workerwire.Client) *Manager {
	m := &Manager{client: c, syncer: s, wake: make(chan struct{}, 1), live: map[composite.Ticket]lease{}, retry: map[composite.Ticket]time.Time{}}
	s.CompositeReady = func(t composite.Ticket) bool { return m.Lookup(t) != nil }
	previous := s.OnChange
	s.OnChange = func(snap *config.Snapshot) {
		if previous != nil {
			previous(snap)
		}
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
	return m
}

func (m *Manager) Lookup(t composite.Ticket) *workerwire.Remote {
	m.mu.RLock()
	l := m.live[t]
	m.mu.RUnlock()
	if !time.Now().Before(l.until) || m.syncer.Status().ObservedRevision > t.Revision {
		return nil
	}
	return l.remote
}

func (m *Manager) Run(ctx context.Context) {
	defer m.client.Close()
	defer func() {
		drain, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for t, l := range m.live {
			m.remove(t)
			_ = l.remote.Release(drain)
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
		}
		s, err := m.syncer.AuthorizedSnapshot()
		if err == nil && m.syncer.Status().ObservedRevision <= s.Revision {
			m.reconcile(ctx, s)
		}
	}
}

func (m *Manager) remove(t composite.Ticket) {
	m.mu.Lock()
	delete(m.live, t)
	m.mu.Unlock()
	m.syncer.CompositeReadinessChanged()
}
func (m *Manager) confirm(t composite.Ticket, r *workerwire.Remote, changed bool) {
	m.mu.Lock()
	m.live[t] = lease{r, time.Now().Add(20 * time.Second)}
	m.mu.Unlock()
	if changed {
		m.syncer.CompositeReadinessChanged()
	}
}

// One writer owns reconciliation. A publication is withdrawn locally before
// release. Failed preparations back off, without holding artifact bytes.
func (m *Manager) reconcile(ctx context.Context, s *config.Snapshot) {
	desired := map[composite.Ticket]composite.Plan{}
	for _, plans := range []map[composite.PublicationKey]composite.Plan{s.Publications.Active, s.Publications.Pending} {
		for _, p := range plans {
			desired[p.Ticket] = p
		}
	}
	for t := range m.retry {
		if _, ok := desired[t]; !ok {
			delete(m.retry, t)
		}
	}
	for t, l := range m.live {
		_, wanted := desired[t]
		probe, stop := context.WithTimeout(ctx, 2*time.Second)
		if !wanted {
			m.remove(t)
			_ = l.remote.Release(probe)
		} else if err := l.remote.Renew(probe); err != nil {
			m.remove(t)
			m.retry[t] = time.Now().Add(5 * time.Second)
		} else {
			m.confirm(t, l.remote, !time.Now().Before(l.until))
		}
		stop()
	}
	var pending []composite.Plan
	for t, p := range desired {
		if m.Lookup(t) == nil && !time.Now().Before(m.retry[t]) {
			pending = append(pending, p)
		}
	}
	slices.SortFunc(pending, func(a, b composite.Plan) int {
		if a.Server != b.Server {
			return strings.Compare(a.Server, b.Server)
		}
		return strings.Compare(a.Exposed, b.Exposed)
	})
	for _, p := range pending {
		if len(m.live) >= 2 || ctx.Err() != nil {
			return
		}
		current, err := m.syncer.AuthorizedSnapshot()
		if err != nil || current.Revision != s.Revision {
			return
		}
		prepare, stop := context.WithTimeout(ctx, 12*time.Second)
		remote, err := m.prepare(prepare, s, p)
		stop()
		if err != nil {
			m.retry[p.Ticket] = time.Now().Add(time.Minute)
			slog.WarnContext(ctx, "composite preparation deferred", "server_id", p.Server, "tool", p.Exposed, "revision", p.Revision, "reason", failure(err))
			continue
		}
		delete(m.retry, p.Ticket)
		m.confirm(p.Ticket, remote, true)
	}
}

func failure(err error) string {
	switch err {
	case workerwire.ErrBusy, workerwire.ErrRejected, workerwire.ErrUnavailable, workerwire.ErrProtocol:
		return err.Error()
	}
	return "artifact unavailable or preparation timed out"
}
func (m *Manager) prepare(ctx context.Context, s *config.Snapshot, p composite.Plan) (*workerwire.Remote, error) {
	// Hash stable identity and all pinned revisions. Never send the ticket,
	// target IDs, schemas from upstreams, or tenant credentials to the worker.
	identity, err := json.Marshal(struct {
		Tenant, Database string
		Ticket           composite.Ticket
	}{s.AuditTenant, s.Upstreams[p.Parent].Tenant, p.Ticket})
	if err != nil {
		return nil, err
	}
	raw, err := store.WorkerArtifact(ctx, m.syncer.Pool, p.Ticket)
	if err != nil {
		return nil, err
	}
	return m.client.Prepare(ctx, workerwire.Spec{Key: workerwire.Digest(identity), Digest: p.Digest, Tool: p.Name, Settings: p.Settings}, raw)
}
