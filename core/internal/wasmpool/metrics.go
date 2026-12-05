package wasmpool

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Plugin identifies a host-owned package record. Never label metrics with
// request data, publication aliases, team names or individual instance IDs.
type Plugin struct{ ID, Version string }

type instruments struct {
	registration                               metric.Registration
	events                                     metric.Int64Counter
	checkout, reset, prepare, invoke, restWait metric.Float64Histogram
	// Preserve cumulative values when one of several scopes drains. Forget a
	// revision entirely when its last pool leaves the registry.
	retired map[Plugin]Stats
}

func (b *Budget) event(ctx context.Context, reason string) {
	b.metrics.events.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (s *Stats) addCounts(v Stats) {
	s.Created += v.Created
	s.Reused += v.Reused
	s.InitFailures += v.InitFailures
	s.ResetFailures += v.ResetFailures
	s.Rejected += v.Rejected
	s.RefillBlocked += v.RefillBlocked
	s.Expired += v.Expired
	s.Oversized += v.Oversized
	s.FailedCalls += v.FailedCalls
	s.Reclaimed += v.Reclaimed
}

func (b *Budget) forget(p *Pool) {
	for other := range b.pools {
		if other.plugin == p.plugin {
			s := b.metrics.retired[p.plugin]
			s.addCounts(p.Stats())
			b.metrics.retired[p.plugin] = s
			return
		}
	}
	delete(b.metrics.retired, p.plugin)
}

func (b *Budget) sample() map[Plugin]Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[Plugin]Stats)
	for p := range b.pools {
		s, ok := out[p.plugin]
		if !ok {
			s = b.metrics.retired[p.plugin]
		}
		v := p.Stats()
		s.MinIdle += v.MinIdle
		s.Idle += v.Idle
		s.Active += v.Active
		s.Draining += v.Draining
		s.Creating += v.Creating
		// A surplus in one security scope cannot cover another scope's deficit.
		s.Deficit += v.Deficit
		s.ReservedBytes += v.ReservedBytes
		s.LinearBytes += v.LinearBytes
		s.IdleBytes += v.IdleBytes
		s.LargestBytes = max(s.LargestBytes, v.LargestBytes)
		s.addCounts(v)
		out[p.plugin] = s
	}
	return out
}

const prefix = "vmcp_wasm_"

func (b *Budget) observe(m metric.Meter) error {
	var err error
	b.metrics.retired = make(map[Plugin]Stats)
	b.metrics.events, err = m.Int64Counter(prefix + "failures_total")
	if err != nil {
		return err
	}
	opts := []metric.Float64HistogramOption{metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.00001, .00005, .0001, .0005, .001, .005, .01, .05, .1, .5, 1, 5)}
	b.metrics.checkout, err = m.Float64Histogram(prefix+"checkout_seconds", opts...)
	if err != nil {
		return err
	}
	b.metrics.reset, err = m.Float64Histogram(prefix+"reset_seconds", opts...)
	if err != nil {
		return err
	}
	// Keep latency series pod-scoped. Synchronous histograms retain label sets
	// after a plugin is retired, unlike the live pool observations below.
	durations := []metric.Float64HistogramOption{metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.00001, .00005, .0001, .0005, .001, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 15, 30, 60)}
	for name, dst := range map[string]*metric.Float64Histogram{"prepare_seconds": &b.metrics.prepare, "invoke_seconds": &b.metrics.invoke, "rest_wait_seconds": &b.metrics.restWait} {
		*dst, err = m.Float64Histogram(prefix+name, durations...)
		if err != nil {
			return err
		}
	}
	var all []metric.Observable
	gauges := map[string]metric.Int64ObservableGauge{}
	for _, name := range []string{"budget_bytes", "reserved_bytes", "warm_target_bytes", "plugin_draining_pools", "plugin_active", "plugin_idle", "plugin_creating", "plugin_min_idle", "plugin_idle_deficit", "plugin_reserved_bytes", "plugin_linear_bytes", "plugin_idle_bytes", "plugin_largest_bytes"} {
		g, err := m.Int64ObservableGauge(prefix + name)
		if err != nil {
			return err
		}
		gauges[name] = g
		all = append(all, g)
	}
	events, err := m.Int64ObservableCounter(prefix + "plugin_events_total")
	if err != nil {
		return err
	}
	all = append(all, events)
	b.metrics.registration, err = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		o.ObserveInt64(gauges["budget_bytes"], int64(b.limit))
		o.ObserveInt64(gauges["reserved_bytes"], int64(b.Reserved()))
		o.ObserveInt64(gauges["warm_target_bytes"], int64(b.WarmTarget()))
		for k, s := range b.sample() {
			id, version := attribute.String("plugin_id", k.ID), attribute.String("plugin_version", k.Version)
			labels := metric.WithAttributes(id, version)
			for name, v := range map[string]int64{
				"draining_pools": int64(s.Draining), "active": int64(s.Active), "idle": int64(s.Idle), "creating": int64(s.Creating),
				"min_idle": int64(s.MinIdle), "idle_deficit": int64(s.Deficit),
				"reserved_bytes": int64(s.ReservedBytes), "linear_bytes": int64(s.LinearBytes),
				"idle_bytes": int64(s.IdleBytes), "largest_bytes": int64(s.LargestBytes),
			} {
				o.ObserveInt64(gauges["plugin_"+name], v, labels)
			}
			for reason, n := range map[string]uint64{
				"created": s.Created, "reused": s.Reused, "init_failed": s.InitFailures, "reset_failed": s.ResetFailures,
				"rejected": s.Rejected, "refill_blocked": s.RefillBlocked, "expired": s.Expired,
				"oversized": s.Oversized, "call_failed": s.FailedCalls, "reclaimed": s.Reclaimed,
			} {
				o.ObserveInt64(events, int64(n), metric.WithAttributes(id, version, attribute.String("event", reason)))
			}
		}
		return ctx.Err()
	}, all...)
	return err
}

func record(ctx context.Context, h metric.Float64Histogram, start time.Time) {
	h.Record(ctx, time.Since(start).Seconds())
}

var success = metric.WithAttributes(attribute.String("outcome", "success"))
var failure = metric.WithAttributes(attribute.String("outcome", "error"))

func outcome(err error) metric.MeasurementOption {
	if err != nil {
		return failure
	}
	return success
}

func (b *Budget) RecordPreparation(ctx context.Context, elapsed time.Duration, err error) {
	b.metrics.prepare.Record(ctx, elapsed.Seconds(), outcome(err))
}

// RecordInvocation pairs total duration and cumulative host wait on the same
// population, including calls rejected before their first REST batch.
func (b *Budget) RecordInvocation(ctx context.Context, elapsed, wait time.Duration, err error) {
	label := outcome(err)
	b.metrics.invoke.Record(ctx, elapsed.Seconds(), label)
	b.metrics.restWait.Record(ctx, wait.Seconds(), label)
}
