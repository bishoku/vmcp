package wasmpool

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel"
)

// Budget belongs to one gateway. Reservations cover the full linear memory
// ceiling from before initialization through physical close, including probes.
type Budget struct {
	limit uint64
	used  atomic.Uint64
	floor atomic.Uint64
	// Lock order is budget then pool. Only creation, retirement and observation
	// need the registry. Normal checkout and return never take this lock.
	mu      sync.Mutex
	pools   map[*Pool]struct{}
	closed  bool
	metrics instruments
}

// NewBudget registers one gateway-wide set of instruments on the application
// meter provider. Construct once after telemetry startup and close after pools.
func NewBudget(limit uint64) (*Budget, error) {
	m := otel.Meter("vmcp/wasm")
	if limit == 0 {
		return nil, ErrCapacity
	}
	b := &Budget{limit: limit, pools: make(map[*Pool]struct{})}
	if err := b.observe(m); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Budget) Reserved() uint64 { return b.used.Load() }

func (b *Budget) WarmTarget() uint64 { return b.floor.Load() }

// Close unregisters observations after all pools drain. Never unregister
// under mu since an SDK collection can be waiting for that lock.
func (b *Budget) Close() error {
	b.mu.Lock()
	if len(b.pools) > 0 {
		b.mu.Unlock()
		return errors.New("WASM pools still attached")
	}
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.mu.Unlock()
	return b.metrics.registration.Unregister()
}

func (b *Budget) attach(p *Pool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	n := uint64(p.cfg.MinIdle) * p.cfg.InstanceBytes
	if n > b.limit-b.floor.Load() {
		return errors.New("aggregate WASM minIdle exceeds gateway budget")
	}
	b.floor.Add(n)
	b.pools[p] = struct{}{}
	return nil
}

func (b *Budget) detach(p *Pool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.pools, p)
	b.forget(p)
	b.floor.Add(-(uint64(p.cfg.MinIdle) * p.cfg.InstanceBytes))
}

// Under pressure reclaim the oldest surplus first. A snapshot lets us avoid
// evicting anything when even the combined surplus could not fit the request.
// Recheck ownership and floor under the donor lock before removing each item.
// Holding mu serializes new reservations and prevents donor Close from returning
// (and closing its runtime) before physical disposal finishes.
func (b *Budget) reserve(ctx context.Context, requester *Pool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	n := requester.cfg.InstanceBytes
	if n > b.limit-b.used.Load() {
		type candidate struct {
			p  *Pool
			i  *instance
			at time.Time
		}
		var idle []candidate
		var available uint64
		for p := range b.pools {
			if p == requester {
				continue
			}
			p.mu.Lock()
			for _, i := range p.idle[:max(0, len(p.idle)-p.cfg.MinIdle)] {
				idle = append(idle, candidate{p, i, i.parked})
				available += p.cfg.InstanceBytes
			}
			p.mu.Unlock()
		}
		if n > b.limit-b.used.Load()+available {
			return false
		}
		sort.Slice(idle, func(i, j int) bool { return idle[i].at.Before(idle[j].at) })
		for _, c := range idle {
			if ctx.Err() != nil {
				return false
			}
			if n <= b.limit-b.used.Load() {
				break
			}
			p := c.p
			p.mu.Lock()
			if len(p.idle) <= p.cfg.MinIdle || p.idle[0] != c.i || c.i.parked != c.at {
				p.mu.Unlock()
				continue
			}
			p.idle[0] = nil
			p.idle = p.idle[1:]
			p.counts.Reclaimed++
			p.mu.Unlock()
			p.drop(c.i)
		}
	}
	if n > b.limit-b.used.Load() {
		return false
	}
	b.used.Add(n)
	return true
}
