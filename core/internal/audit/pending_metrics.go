package audit

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PendingMetrics samples the database independently of metric readers. A failed
// or timed-out refresh removes the sample until another refresh succeeds.
type PendingMetrics struct {
	latest                atomic.Pointer[PendingStatus]
	failures, lastSuccess atomic.Int64
}

func StartPendingMetrics(ctx context.Context, pool *pgxpool.Pool) (*PendingMetrics, func()) {
	return samplePendingMetrics(ctx, func(c context.Context) (PendingStatus, error) { return Pending(c, pool) })
}
func samplePendingMetrics(ctx context.Context, load func(context.Context) (PendingStatus, error)) (*PendingMetrics, func()) {
	refresh, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	m := new(PendingMetrics)
	go func() { defer close(done); m.run(refresh, load) }()
	return m, func() { stop(); <-done }
}

func (m *PendingMetrics) run(ctx context.Context, load func(context.Context) (PendingStatus, error)) {
	for ctx.Err() == nil {
		started := time.Now()
		query, cancel := context.WithTimeout(ctx, WriteTimeout)
		sample, err := load(query)
		cancel()
		if err == nil {
			m.lastSuccess.Store(time.Now().Unix())
			m.latest.Store(&sample)
		} else {
			if ctx.Err() == nil {
				m.failures.Add(1)
			}
			m.latest.Store(nil)
		}
		// Space expensive scans apart without caching a failed sample.
		select {
		case <-ctx.Done():
			return
		case <-time.After(pendingDelay(time.Since(started))):
		}
	}
}
func (m *PendingMetrics) AppendTo(gauges map[string]float64) {
	gauges["audit_pending_sample_failures_total"] = float64(m.failures.Load())
	gauges["audit_pending_sample_last_success_timestamp_seconds"] = float64(m.lastSuccess.Load())
	if s := m.latest.Load(); s != nil {
		gauges["audit_incomplete"] = float64(s.Incomplete)
		gauges["audit_oldest_incomplete_seconds"] = s.OldestIncompleteAgeSeconds
	}
}

// AppendTo exposes the same process counters on both planes without querying
// PostgreSQL. Durable backlog samples are collected separately by PendingMetrics.
func (a Counters) AppendTo(g map[string]float64) {
	g["audit_failed_writes_total"] = float64(a.FailedWrites)
	g["audit_dropped_total"] = float64(a.Dropped)
	g["audit_queue_pending"] = float64(a.Pending)
	g["audit_strict_queue_wait_seconds_total"] = float64(a.QueueWaitNanos) / 1e9
	g["audit_strict_dequeued_total"] = float64(a.Dequeued)
	g["audit_strict_batches_total"] = float64(a.Batches)
	g["audit_strict_failed_outcomes_total"] = float64(a.FailedOutcomes)
	g["audit_strict_blocked_admissions_total"] = float64(a.BlockedAdmissions)
	g["audit_payloads_omitted_total"] = float64(a.PayloadsOmitted)
	g["audit_pending_bytes"] = float64(a.PendingBytes)
	g["audit_relax_oldest_pending_seconds"] = float64(a.OldestPendingAgeSeconds)
}

func pendingDelay(cost time.Duration) time.Duration {
	return min(2*time.Minute, max(30*time.Second, 30*cost))
}
