// Package wasmpool manages exclusive, reusable WASM instances in the gateway.
// Each pool belongs to one immutable plugin revision and security scope. The
// caller owns the compiled module and closes it only after all its pools drain.
package wasmpool

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

var (
	ErrCapacity = errors.New("WASM linear memory budget exhausted")
	ErrClosed   = errors.New("WASM pool closed")
	ErrReset    = errors.New("invalid or failed vmcp_reset")
)

// Budget is shared by all pools in one gateway. Charge the configured memory
// ceiling before initialization, including during reset and physical close.
type Budget struct {
	Limit uint64 // immutable bytes, excludes compiled code and host memory
	used  atomic.Uint64
	floor atomic.Uint64
}

func (b *Budget) Reserved() uint64 { return b.used.Load() }

// WarmTarget reports the aggregate configured floor, not an additional
// reservation. Active demand may temporarily consume this headroom.
func (b *Budget) WarmTarget() uint64 { return b.floor.Load() }

func (b *Budget) acquire(counter *atomic.Uint64, n uint64) bool {
	for {
		old := counter.Load()
		if n > b.Limit-old {
			return false
		}
		if counter.CompareAndSwap(old, old+n) {
			return true
		}
	}
}

type Config struct {
	MinIdle                                          int
	IdleTimeout, Lifetime, ResetTimeout, InitTimeout time.Duration
	MaxUses                                          uint64
	InstanceBytes, RetainBytes                       uint64
}

// Stats is sampled in memory. LinearBytes is the sum of last observed memory
// sizes at exclusive lifecycle boundaries. It can lag growth during a call.
// ReservedBytes includes instances under construction. Neither measures RSS.
type Stats struct {
	MinIdle, Idle, Active, Creating, Deficit                              int
	ReservedBytes, LinearBytes, IdleBytes, LargestBytes                   uint64
	Created, Reused, InitFailures, ResetFailures, Rejected, RefillBlocked uint64
	Expired, Oversized, FailedCalls                                       uint64
}

type instance struct {
	m            api.Module
	reset        api.Function
	born, parked time.Time
	uses, bytes  uint64
}

type Pool struct {
	cfg     Config
	budget  *Budget
	runtime wazero.Runtime
	code    wazero.CompiledModule
	life    context.Context
	cancel  context.CancelFunc
	wake    chan struct{}
	mu      sync.Mutex
	wg      sync.WaitGroup
	idle    []*instance
	live    map[*instance]struct{}
	counts  Stats
	closed  sync.Once
}

// New starts asynchronous warmup. The supplied runtime must enforce InstanceBytes with
// wazero's page limit and enable WithCloseOnContextDone for guest deadlines.
func New(cfg Config, b *Budget, r wazero.Runtime, code wazero.CompiledModule) (*Pool, error) {
	if b == nil || r == nil || code == nil || cfg.MinIdle < 0 ||
		cfg.InstanceBytes == 0 || cfg.InstanceBytes > b.Limit || uint64(cfg.MinIdle) > b.Limit/cfg.InstanceBytes ||
		cfg.RetainBytes == 0 || cfg.RetainBytes > cfg.InstanceBytes || cfg.IdleTimeout <= 0 ||
		cfg.Lifetime <= 0 || cfg.ResetTimeout <= 0 || cfg.InitTimeout <= 0 || cfg.MaxUses == 0 {
		return nil, errors.New("invalid WASM pool configuration or impossible minIdle")
	}
	f := code.ExportedFunctions()["vmcp_reset"]
	if f == nil || len(f.ParamTypes()) != 0 || len(f.ResultTypes()) != 1 || f.ResultTypes()[0] != api.ValueTypeI32 || code.ExportedMemories()["memory"] == nil {
		return nil, ErrReset
	}
	if !b.acquire(&b.floor, uint64(cfg.MinIdle)*cfg.InstanceBytes) {
		return nil, errors.New("aggregate WASM minIdle exceeds gateway budget")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Pool{
		cfg: cfg, budget: b, runtime: r, code: code,
		life: ctx, cancel: cancel, wake: make(chan struct{}, 1),
		live: make(map[*instance]struct{}),
	}
	p.wg.Go(p.maintain)
	return p, nil
}

func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.counts
	s.MinIdle = p.cfg.MinIdle
	s.Idle = len(p.idle)
	s.Deficit = max(0, s.MinIdle-s.Idle)
	s.Active = len(p.live) - s.Idle
	s.ReservedBytes = uint64(len(p.live)+s.Creating) * p.cfg.InstanceBytes
	for i := range p.live {
		s.LinearBytes += i.bytes
		s.LargestBytes = max(s.LargestBytes, i.bytes)
	}
	for _, i := range p.idle {
		s.IdleBytes += i.bytes
	}
	return s
}

func (p *Pool) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Close prevents admission before waiting. Cancellation interrupts active
// guest calls and prefill. Never close a borrowed module under its caller.
func (p *Pool) Close() { p.closed.Do(p.drain) }

func (p *Pool) drain() {
	defer p.budget.floor.Add(-(uint64(p.cfg.MinIdle) * p.cfg.InstanceBytes))
	p.mu.Lock()
	p.cancel()
	p.mu.Unlock()
	p.wg.Wait()
	p.mu.Lock()
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, i := range idle {
		p.drop(i)
	}
}

func (p *Pool) drop(i *instance) {
	_ = i.m.Close(context.Background())
	p.mu.Lock()
	delete(p.live, i)
	p.budget.used.Add(-p.cfg.InstanceBytes)
	p.mu.Unlock()
}

func (p *Pool) instantiate(ctx context.Context, warm bool) (*instance, error) {
	p.mu.Lock()
	if !p.budget.acquire(&p.budget.used, p.cfg.InstanceBytes) {
		if warm {
			p.counts.RefillBlocked++
		} else {
			p.counts.Rejected++
		}
		p.mu.Unlock()
		return nil, ErrCapacity
	}
	p.counts.Creating++
	p.mu.Unlock()
	// Initialization never inherits a request's host callbacks or credentials.
	init, cancel := context.WithTimeout(p.life, p.cfg.InitTimeout)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	m, err := p.runtime.InstantiateModule(init, p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	var i *instance
	if err == nil && init.Err() != nil {
		err = init.Err()
		_ = m.Close(context.Background())
	}
	if err == nil {
		i = &instance{m: m, reset: m.ExportedFunction("vmcp_reset"), born: time.Now(), bytes: uint64(m.Memory().Size())}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.counts.Creating--
	if err != nil {
		p.counts.InitFailures++
		p.budget.used.Add(-p.cfg.InstanceBytes)
		return nil, err
	}
	p.live[i] = struct{}{}
	p.counts.Created++
	return i, nil
}

func (p *Pool) borrow(ctx context.Context) (*instance, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		n := len(p.idle)
		if n == 0 {
			p.mu.Unlock()
			return p.instantiate(ctx, false)
		}
		i := p.idle[n-1]
		p.idle[n-1] = nil
		p.idle = p.idle[:n-1]
		expired := time.Since(i.born) >= p.cfg.Lifetime || i.m.IsClosed()
		if expired {
			p.counts.Expired++
		} else {
			p.counts.Reused++
		}
		p.mu.Unlock()
		if n <= p.cfg.MinIdle {
			p.signal()
		}
		if !expired {
			return i, nil
		}
		p.drop(i)
	}
}

// Run lends a module exclusively. The callback must not retain the module or
// return before its host work drains. A cleanup failure retires the instance
// without invalidating an already completed operation or inviting a replay.
func (p *Pool) Run(parent context.Context, fn func(context.Context, api.Module) error) error {
	p.mu.Lock()
	if p.life.Err() != nil {
		p.mu.Unlock()
		return ErrClosed
	}
	p.wg.Add(1)
	p.mu.Unlock()
	defer p.wg.Done()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	i, err := p.borrow(ctx)
	if err != nil {
		return err
	}
	healthy := false
	defer func() {
		if !healthy {
			p.mu.Lock()
			p.counts.FailedCalls++
			p.mu.Unlock()
			p.drop(i)
			return
		}
		p.recycle(i)
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = fn(ctx, i.m); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	healthy = !i.m.IsClosed()
	return nil
}

func (p *Pool) recycle(i *instance) {
	i.uses++
	if i.uses >= p.cfg.MaxUses || time.Since(i.born) >= p.cfg.Lifetime || p.life.Err() != nil {
		p.mu.Lock()
		p.counts.Expired++
		p.mu.Unlock()
		p.drop(i)
		return
	}
	// No Exchange is bound here. A guest cannot initiate another REST step.
	ctx, cancel := context.WithTimeout(p.life, p.cfg.ResetTimeout)
	result, err := i.reset.Call(ctx)
	ok := err == nil && ctx.Err() == nil && len(result) == 1 && result[0] == 0 && !i.m.IsClosed()
	cancel()
	if !ok {
		p.mu.Lock()
		p.counts.ResetFailures++
		p.mu.Unlock()
		p.drop(i)
		return
	}
	p.park(i)
}

func (p *Pool) park(i *instance) bool {
	size := uint64(i.m.Memory().Size())
	p.mu.Lock()
	if size > p.cfg.RetainBytes {
		p.counts.Oversized++
		p.mu.Unlock()
		p.drop(i)
		return false
	}
	i.bytes = size
	i.parked = time.Now()
	p.idle = append(p.idle, i)
	p.mu.Unlock()
	return true
}

// One maintainer per pool serializes warmup. Borrow wakes it as soon as the
// floor is breached. Periodic retry also covers temporary budget pressure,
// failed initialization and lifetime retirement without a tight retry loop.
func (p *Pool) maintain() {
	tick := time.NewTicker(max(10*time.Millisecond, min(time.Second, p.cfg.IdleTimeout, p.cfg.Lifetime)))
	defer tick.Stop()
	for {
		p.trim(time.Now())
		for p.life.Err() == nil {
			p.mu.Lock()
			need := len(p.idle) < p.cfg.MinIdle
			p.mu.Unlock()
			if !need {
				break
			}
			i, err := p.instantiate(p.life, true)
			if err != nil || !p.park(i) {
				break
			}
		}
		select {
		case <-p.life.Done():
			return
		case <-tick.C:
		case <-p.wake:
		}
	}
}

func (p *Pool) trim(now time.Time) {
	p.mu.Lock()
	var retire []*instance
	keep := p.idle[:0]
	for _, i := range p.idle {
		if now.Sub(i.born) >= p.cfg.Lifetime || i.m.IsClosed() {
			retire = append(retire, i)
		} else {
			keep = append(keep, i)
		}
	}
	clear(p.idle[len(keep):])
	// Park order is oldest first. Idle timeout applies only to surplus.
	for len(keep) > p.cfg.MinIdle && now.Sub(keep[0].parked) >= p.cfg.IdleTimeout {
		retire = append(retire, keep[0])
		keep[0] = nil
		keep = keep[1:]
	}
	p.idle = keep
	p.counts.Expired += uint64(len(retire))
	p.mu.Unlock()
	for _, i := range retire {
		p.drop(i)
	}
}
