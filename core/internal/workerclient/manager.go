// Package workerclient manages a dedicated worker for one gateway. All SQL,
// package transfer and readiness probes run outside the invocation path.
package workerclient

import (
	"context"
	"encoding/json"
	"errors"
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
	remote    *workerwire.Remote
	until     time.Time
	suspended bool
}
type backoff struct {
	until     time.Time
	transport bool
	// An artifact read is fenced by the transaction revision. A concurrent
	// edit may invalidate that read even when the publication did not change.
	artifactRevision int64
}
type Manager struct {
	observations
	client *workerwire.Client
	syncer *snapshot.Syncer
	wake   chan struct{}
	mu     sync.RWMutex
	leases map[composite.Ticket]lease
	retry  map[composite.Ticket]backoff
}

// Attach before starting the syncer. Its readiness callback must never wait on
// network I/O, including a slow prepare or a publication being drained.
func Attach(s *snapshot.Syncer, c *workerwire.Client) *Manager {
	m := &Manager{
		observations: observations{refresh: make(chan struct{}, 1), reasons: map[composite.Ticket]string{}},
		client:       c, syncer: s, wake: make(chan struct{}, 1),
		leases: map[composite.Ticket]lease{}, retry: map[composite.Ticket]backoff{},
	}
	s.CompositeReady = func(t composite.Ticket) bool { return m.acknowledged(t) != nil }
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
	// Only dispatch from the current authorized snapshot. The snapshot builder
	// checks the lease directly because it is constructing the next catalog.
	s, err := m.syncer.AuthorizedSnapshot()
	if err != nil || m.syncer.Status().ObservedRevision > s.Revision {
		return nil
	}
	p, ok := s.Publications.Active[t.PublicationKey]
	if !ok || p.Ticket != t {
		return nil
	}
	return m.acknowledged(t)
}

func (m *Manager) acknowledged(t composite.Ticket) *workerwire.Remote {
	m.mu.RLock()
	l := m.leases[t]
	m.mu.RUnlock()
	if l.suspended || !time.Now().Before(l.until) {
		return nil
	}
	return l.remote
}

func (m *Manager) Run(ctx context.Context) {
	defer m.client.Close()
	monitor, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); m.observe(monitor) }()
	defer func() { stop(); <-done }()
	defer func() {
		drain, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for t, l := range m.leases {
			m.remove(t)
			m.release(drain, t, l.remote)
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		renew := false
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-tick.C:
			renew = true
		case <-m.client.Recheck():
			renew = true
		}
		s, err := m.syncer.AuthorizedSnapshot()
		if err == nil && m.syncer.Status().ObservedRevision <= s.Revision {
			m.reconcile(ctx, s, renew)
		}
	}
}

func (m *Manager) release(ctx context.Context, t composite.Ticket, r *workerwire.Remote) {
	if err := r.Release(ctx); err != nil {
		m.releaseFailures.Add(1)
		slog.WarnContext(ctx, "composite release unconfirmed", "server_id", t.Server, "tool", t.Exposed, "since_revision", t.SinceRevision, "reason", workerwire.Reason(err))
	}
}

func (m *Manager) remove(t composite.Ticket) {
	m.mu.Lock()
	r := m.leases[t].remote
	delete(m.leases, t)
	m.mu.Unlock()
	r.Retire()
}
func (m *Manager) confirm(t composite.Ticket, r *workerwire.Remote, changed bool) {
	m.mu.Lock()
	m.leases[t] = lease{remote: r, until: time.Now().Add(freshness)}
	m.mu.Unlock()
	if changed {
		m.syncer.CompositeReadinessChanged()
	}
}

// An uncertain receipt reserves its slot, but never grants dispatch. A
// successful renewal after suspension creates a fresh local handle so old
// streams cannot resume. Only a definite receipt mismatch needs the package.
func (m *Manager) checkLease(ctx context.Context, t composite.Ticket, l lease) {
	r := l.remote
	var err error
	if l.suspended {
		r, err = l.remote.Recover(ctx)
	} else {
		err = r.Renew(ctx)
	}
	if err == nil {
		m.confirm(t, r, l.suspended || !time.Now().Before(l.until))
		if l.suspended {
			m.recovered.Add(1)
			m.reason(t, "", "recovered", true)
			m.resample()
		}
		return
	}
	m.reason(t, workerwire.Reason(err))
	if errors.Is(err, workerwire.ErrReceipt) {
		m.remove(t)
		if !l.suspended {
			m.retry[t] = backoff{until: time.Now().Add(5 * time.Second)}
		}
	} else if !l.suspended {
		m.mu.Lock()
		m.leases[t] = lease{remote: l.remote, suspended: true}
		m.mu.Unlock()
		l.remote.Retire()
	}
	if !l.suspended {
		m.lost.Add(1)
		m.syncer.CompositeReadinessChanged()
		m.resample()
	}
}

// One writer owns reconciliation. A publication is withdrawn locally before
// release. Failed preparations back off, without holding artifact bytes.
func (m *Manager) reconcile(ctx context.Context, s *config.Snapshot, renew bool) {
	desired := map[composite.Ticket]composite.Plan{}
	for _, plans := range []map[composite.PublicationKey]composite.Plan{s.Publications.Active, s.Publications.Pending} {
		for _, p := range plans {
			desired[p.Ticket] = p
		}
	}
	m.mu.Lock()
	for t := range m.reasons {
		if _, ok := desired[t]; !ok {
			delete(m.reasons, t)
		}
	}
	m.mu.Unlock()
	for t := range m.retry {
		if _, ok := desired[t]; !ok {
			delete(m.retry, t)
		}
	}
	for t, l := range m.leases {
		_, wanted := desired[t]
		if wanted && !renew && (l.suspended || time.Now().Before(l.until)) {
			continue
		}
		probe, stop := context.WithTimeout(ctx, 2*time.Second)
		if !wanted {
			m.remove(t)
			m.release(probe, t, l.remote)
			m.resample()
		} else {
			m.checkLease(probe, t, l)
		}
		stop()
	}
	var pending []composite.Plan
	for t, p := range desired {
		if _, held := m.leases[t]; held {
			continue
		}
		delay := m.retry[t]
		if delay.transport {
			// A failed preparation must not poll PostgreSQL during an outage.
			// A successful probe permits another prepare, never a tool invocation.
			sample := m.latest.Load()
			if sample == nil || sample.reason != "ok" || time.Since(sample.at) >= freshness {
				continue
			}
		}
		retryRead := delay.artifactRevision != 0 && delay.artifactRevision != s.Revision
		if retryRead || !time.Now().Before(delay.until) {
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
		if len(m.leases) >= workerwire.PublicationLimit {
			m.reason(p.Ticket, "capacity")
			continue
		}
		if ctx.Err() != nil {
			return
		}
		current, err := m.syncer.AuthorizedSnapshot()
		if err != nil || current.Revision != s.Revision {
			return
		}
		prepare, stop := context.WithTimeout(ctx, 12*time.Second)
		m.reason(p.Ticket, "preparing")
		began := time.Now()
		m.attempts.Add(1)
		remote, err := m.prepare(prepare, p)
		elapsed := time.Since(began)
		m.duration.Add(uint64(elapsed))
		m.resample()
		stop()
		if err != nil {
			delay := backoff{until: time.Now().Add(time.Minute)}
			m.failures.Add(1)
			reason := workerwire.Reason(err)
			if errors.Is(err, workerwire.ErrUnavailable) {
				delay.transport = true
				delay.until = time.Now().Add(5 * time.Second)
			}
			if errors.Is(err, errArtifact) {
				reason = "artifact"
				delay.artifactRevision = s.Revision
			}
			m.retry[p.Ticket] = delay
			m.reason(p.Ticket, reason, "revision", s.Revision, "duration_ms", elapsed.Milliseconds(), "retry_at", delay.until)
			continue
		}
		delete(m.retry, p.Ticket)
		m.confirm(p.Ticket, remote, true)
		m.reason(p.Ticket, "", "revision", s.Revision, "duration_ms", elapsed.Milliseconds())
	}
}

var errArtifact = errors.New("artifact unavailable")

func (m *Manager) prepare(ctx context.Context, p composite.Plan) (*workerwire.Remote, error) {
	// Hash stable identity and all pinned revisions. Never send the ticket,
	// target IDs, schemas from upstreams, or tenant credentials to the worker.
	identity, err := json.Marshal(p.Ticket)
	if err != nil {
		return nil, err
	}
	raw, err := store.CompositeArtifact(ctx, m.syncer.Pool, p)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errArtifact
	}
	return m.client.Prepare(ctx, workerwire.Spec{Key: workerwire.Digest(identity), Digest: p.Digest, Tool: p.Name, Settings: p.Settings}, raw)
}
