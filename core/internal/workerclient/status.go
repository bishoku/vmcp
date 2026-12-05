package workerclient

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

const freshness = 20 * time.Second

type sample struct {
	at       time.Time
	reason   string
	capacity workerwire.Capacity
}
type observations struct {
	latest  atomic.Pointer[sample]
	refresh chan struct{}
	// Protected by Manager.mu. Never hold the lock across a probe or prepare.
	reasons                                              map[composite.Ticket]string
	attempts, failures, lost, releaseFailures, recovered atomic.Uint64
	duration                                             atomic.Uint64
}

func (m *Manager) observe(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		probe, stop := context.WithTimeout(ctx, 2*time.Second)
		c, err := m.client.Capacity(probe)
		stop()
		if ctx.Err() != nil {
			return
		}
		next := &sample{time.Now(), workerwire.Reason(err), c}
		old := m.latest.Swap(next)
		if old == nil || old.reason != next.reason {
			level := slog.LevelInfo
			if err != nil {
				level = slog.LevelWarn
			}
			slog.Log(ctx, level, "composite worker probe", "status", next.reason)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.refresh:
		case <-tick.C:
		}
	}
}
func (m *Manager) resample() {
	select {
	case m.refresh <- struct{}{}:
	default:
	}
}

func (m *Manager) reason(t composite.Ticket, reason string, details ...any) {
	m.mu.Lock()
	old := m.reasons[t]
	if reason == "" {
		delete(m.reasons, t)
	} else {
		m.reasons[t] = reason
	}
	m.mu.Unlock()
	if old == reason || reason == "preparing" {
		return
	}
	level := slog.LevelWarn
	if reason == "" {
		reason = "acknowledged"
		level = slog.LevelInfo
	}
	fields := []any{"server_id", t.Server, "tool", t.Exposed, "since_revision", t.SinceRevision, "settings_revision", t.SettingsRevision, "status", reason}
	slog.Log(context.Background(), level, "composite publication", append(fields, details...)...)
}

// Status contains only aggregate diagnostics. A probe is advisory and cannot
// grant a lease, extend authorization freshness or take normal tools offline.
type Status struct {
	Configured       bool                 `json:"configured"`
	Probe            string               `json:"probe"`
	SampleAgeSeconds *float64             `json:"sampleAgeSeconds,omitempty"`
	Capacity         *workerwire.Capacity `json:"capacity,omitempty"`
	Ready            int                  `json:"readyPublications"`
	Pending          int                  `json:"pendingPublications"`
	Invalid          int                  `json:"invalidTools"`
	Reasons          map[string]int       `json:"pendingReasons"`
}

// Report uses only local state, even when worker and database are unavailable.
func Report(s *snapshot.Syncer, m *Manager) Status {
	out := Status{Configured: m != nil, Probe: "disabled", Reasons: map[string]int{}}

	now := time.Now()
	if m != nil {
		out.Probe = "starting"
		if p := m.latest.Load(); p != nil {
			age := now.Sub(p.at)
			seconds := max(0, age.Seconds())
			out.SampleAgeSeconds = &seconds
			out.Probe = p.reason
			if age >= freshness {
				out.Probe = "stale"
			} else if p.reason == "ok" {
				c := p.capacity
				out.Capacity = &c
			}
		}
	}
	snap := s.Snapshot()
	if snap == nil {
		return out
	}
	state := s.Status()
	current := state.Ready && state.Revision == snap.Revision && state.ObservedRevision <= snap.Revision
	out.Invalid = len(snap.Publications.Invalid)
	count := func(t composite.Ticket, active bool) {
		// Keep the read lock short even for a large pending catalog.
		var l lease
		var pending string
		if m != nil {
			m.mu.RLock()
			l, pending = m.leases[t], m.reasons[t]
			m.mu.RUnlock()
		}
		reason := "waiting"
		switch {
		case m == nil:
			reason = "disabled"
		case !current:
			reason = "snapshot"
		case l.remote != nil && !l.suspended:
			if !now.Before(l.until) {
				reason = "expired"
			} else if active {
				out.Ready++
				return
			} else {
				reason = "activation"
			}
		case pending != "":
			reason = pending
		}
		out.Pending++
		out.Reasons[reason]++
	}
	for _, p := range snap.Publications.Active {
		count(p.Ticket, true)
	}
	for _, p := range snap.Publications.Pending {
		count(p.Ticket, false)
	}
	return out
}

func flag(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
func AppendTo(g map[string]float64, s *snapshot.Syncer, m *Manager) {
	st := Report(s, m)
	g["composite_configured"] = flag(st.Configured)
	g["composite_worker_up"] = flag(st.Probe == "ok")
	g["composite_publications_ready"] = float64(st.Ready)
	g["composite_publications_pending"] = float64(st.Pending)
	g["composite_tools_invalid"] = float64(st.Invalid)
	if m == nil {
		return
	}
	for _, name := range []string{"waiting", "snapshot", "expired", "activation", "preparing", "capacity", "artifact", "timeout", "canceled", "tls", "receipt", "memory", "busy", "unavailable", "rejected", "protocol", "other"} {
		g["composite_pending_"+name] = float64(st.Reasons[name])
	}
	for _, name := range []string{"starting", "stale", "tls", "timeout", "unavailable", "protocol"} {
		g["composite_probe_"+name] = flag(st.Probe == name)
	}
	if st.SampleAgeSeconds != nil {
		g["composite_sample_age_seconds"] = *st.SampleAgeSeconds
	}
	if c := st.Capacity; c != nil {
		g["composite_publications_loaded"] = float64(c.Publications)
		g["composite_publications_limit"] = float64(c.PublicationLimit)
		g["composite_modules_compiled"] = float64(c.Modules)
		g["composite_memory_reserved_bytes"] = float64(c.ReservedMiB) * (1 << 20)
		g["composite_memory_limit_bytes"] = float64(c.MemoryMiB) * (1 << 20)
		g["composite_calls_active"] = float64(c.Active)
		g["composite_calls_limit"] = float64(c.ActiveLimit)
		g["composite_calls_waiting"] = float64(c.Waiting)
		g["composite_waiting_limit"] = float64(c.WaitingLimit)
		g["composite_preparing"] = flag(c.Preparing)
		// Worker restarts are independent. Export process-lifetime samples as gauges.
		g["composite_worker_init_failures"] = float64(c.InitFailures)
		g["composite_worker_execution_failures"] = float64(c.ExecutionFailures)
		g["composite_worker_output_failures"] = float64(c.OutputFailures)
	}
	g["composite_prepare_total"] = float64(m.attempts.Load())
	g["composite_prepare_failed_total"] = float64(m.failures.Load())
	g["composite_prepare_seconds_total"] = float64(m.duration.Load()) / float64(time.Second)
	g["composite_leases_recovered_total"] = float64(m.recovered.Load())
	g["composite_release_failed_total"] = float64(m.releaseFailures.Load())
	g["composite_leases_lost_total"] = float64(m.lost.Load())
	m.client.AppendTo(g)
}
