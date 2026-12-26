// Package health probes upstreams in the background and publishes what this node sees,
// so operators can tell a dead upstream from a misconfigured one before an agent does.
package health

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

const probeTimeout = 10 * time.Second

// Snapshots provides the current configuration.
type Snapshots interface{ Snapshot() *config.Snapshot }

// Checker probes every enabled upstream each Interval. Results go to Postgres (one row per
// upstream and node) and into the circuit breakers, so a recovered upstream is let back in
// without waiting for an agent to be the guinea pig.
type Checker struct {
	Pool      *pgxpool.Pool
	Snap      Snapshots
	Breakers  *resilience.Registry
	Node      string
	Interval  time.Duration
	Log       *slog.Logger
	recording logdiag.Dependency
}

// Run checks until ctx is done. It does nothing when Interval is not positive.
func (c *Checker) Run(ctx context.Context) {
	if c.Interval <= 0 {
		return
	}
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		c.CheckOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// CheckOnce probes all upstreams concurrently and records the results.
func (c *Checker) CheckOnce(ctx context.Context) {
	ctx = netpolicy.WithoutHTTPTracing(ctx)
	snapshot := c.Snap.Snapshot()
	var targets []config.Upstream
	for _, up := range snapshot.Upstreams {
		if up.Kind != "local" && up.Kind != "composite_rest" && up.REST == nil && up.Kind != "rest" {
			targets = append(targets, up)
		}
	}
	if len(targets) == 0 {
		return
	}
	jobs := make(chan config.Upstream)
	results := make(chan observation, 16)
	var wg sync.WaitGroup
	for range min(16, len(targets)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer lifecycle.Guard(ctx, "health probe")
			for up := range jobs {
				result := c.check(ctx, up)
				select {
				case results <- result:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer lifecycle.Guard(ctx, "health dispatch")
		defer close(results)
		defer wg.Wait()
		defer close(jobs)
		for _, up := range targets {
			select {
			case jobs <- up:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Flush partial groups promptly even when another endpoint is slow.
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	batch := make([]observation, 0, 64)
	flush := func() {
		if len(batch) > 0 && ctx.Err() == nil {
			c.record(ctx, batch)
		}
		batch = batch[:0]
	}
	for {
		select {
		case result, ok := <-results:
			if !ok {
				flush()
				return
			}
			batch = append(batch, result)
			if len(batch) == cap(batch) {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

type observation struct {
	id, state, breaker, url string
	latency                 int64
	message                 *string
}

func (c *Checker) check(ctx context.Context, up config.Upstream) observation {
	started := time.Now()
	url, took, err := Probe(ctx, up)
	br := c.Breakers.Get(up.ID)
	state, breaker := "healthy", "closed"
	var msg *string
	if err != nil {
		state = "unhealthy"
		if c.Log != nil && ctx.Err() == nil {
			reason, _ := netpolicy.Diagnostic(err)
			c.Log.WarnContext(ctx, "upstream health check failed", "upstream", up.Slug, "reason", reason, "duration_ms", time.Since(started).Milliseconds())
		}
		s := strings.ReplaceAll(strings.ToValidUTF8(err.Error(), "�"), "\x00", "�")
		msg = &s
		if br != nil && resilience.Classify(ctx, err) == resilience.Failed {
			br.Failure()
		}
	} else if br != nil {
		br.Success()
	}
	if br != nil {
		breaker = br.State().String()
	}
	return observation{up.ID, state, breaker, url, took.Milliseconds(), msg}
}

func (c *Checker) record(ctx context.Context, batch []observation) {
	var ids, states, breakers, urls []string
	var delays []int64
	var messages []*string
	for _, r := range batch {
		ids = append(ids, r.id)
		states = append(states, r.state)
		breakers = append(breakers, r.breaker)
		urls = append(urls, r.url)
		delays = append(delays, r.latency)
		messages = append(messages, r.message)
	}
	// Ignore upstreams removed during probing. Stable lock order across pods.
	_, err := c.Pool.Exec(ctx, `INSERT INTO upstream_health(upstream_id,node,state,breaker,url,latency_ms,error,checked_at)
 SELECT u.id,$1,r.state,r.breaker,r.url,r.delay,r.message,now()
 FROM unnest($2::uuid[],$3::text[],$4::text[],$5::text[],$6::bigint[],$7::text[]) r(id,state,breaker,url,delay,message)
 JOIN upstreams u ON u.id=r.id ORDER BY u.id
 ON CONFLICT(upstream_id,node) DO UPDATE SET state=excluded.state,breaker=excluded.breaker,
 url=excluded.url,latency_ms=excluded.latency_ms,error=excluded.error,checked_at=excluded.checked_at`, c.Node, ids, states, breakers, urls, delays, messages)
	// A concurrent upstream deletion can race the join and fail its FK
	// check. Isolate that row without multiplying retries on transport errors.
	var pgErr *pgconn.PgError
	if len(batch) > 1 && errors.As(err, &pgErr) && pgErr.Code == "23503" {
		mid := len(batch) / 2
		c.record(ctx, batch[:mid])
		c.record(ctx, batch[mid:])
		return
	}
	c.recording.Observe(ctx, c.Log, slog.LevelWarn, "upstream health recording", err, "count", len(batch))
}

// Probe connects to the upstream (trying its URLs in order) and returns the URL that answered.
func Probe(ctx context.Context, up config.Upstream) (url string, took time.Duration, err error) {
	if up.Kind == "composite_rest" {
		return "", 0, errors.New("composite tools have no connection to probe")
	}
	if up.Kind == "local" {
		return "", 0, errors.New("local tools run inside VMCP")
	}
	if up.Kind == "rest" || up.REST != nil {
		return up.URL, 0, errors.New("REST upstreams require explicit operation tests")
	}
	urls := append([]string{up.URL}, up.FallbackURLs...)
	for _, u := range urls {
		start := time.Now()
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		var conn upstream.Conn
		if conn, err = upstream.OpenAuth(up.Transport, u, up.Headers, up.TLS, up.OAuth); err == nil {
			_, err = conn.Initialize(pctx)
			_ = conn.Close(pctx)
		}
		cancel()
		if err == nil {
			return u, time.Since(start), nil
		}
	}
	return urls[len(urls)-1], 0, err
}
