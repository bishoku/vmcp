// Package wasmpool manages exclusive, reusable WASM instances in the gateway.
// Each pool belongs to one immutable plugin revision and security scope. The
// caller owns the compiled module and closes it only after all its pools drain.
package wasmpool

import (
	"context"
	"errors"
	"sync"

	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

var (
	ErrCapacity = errors.New("WASM linear memory budget exhausted")
	ErrClosed   = errors.New("WASM pool closed")
	ErrReset    = errors.New("invalid or failed vmcp_reset")
)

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
	MinIdle, Idle, Active, Creating, Deficit, Draining                    int
	ReservedBytes, LinearBytes, IdleBytes, LargestBytes                   uint64
	Created, Reused, InitFailures, ResetFailures, Rejected, RefillBlocked uint64
	Expired, Oversized, FailedCalls, Reclaimed                            uint64
}

type instance struct {
	m            api.Module
	reset        api.Function
	born, parked time.Time
	uses, bytes  uint64
}

type Pool struct {
	plugin  Plugin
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
	retired sync.Once
	closed  sync.Once
}

// New probes initialization and reset before starting asynchronous warmup.
// The supplied runtime must enforce InstanceBytes with wazero's page limit
// and enable WithCloseOnContextDone for guest deadlines.
func New(parent context.Context, plugin Plugin, cfg Config, b *Budget, r wazero.Runtime, code wazero.CompiledModule) (*Pool, error) {
	if plugin.ID == "" || plugin.Version == "" || b == nil || r == nil || code == nil || cfg.MinIdle < 0 ||
		cfg.InstanceBytes == 0 ||
		cfg.RetainBytes == 0 || cfg.RetainBytes > cfg.InstanceBytes || cfg.IdleTimeout <= 0 ||
		cfg.Lifetime <= 0 || cfg.ResetTimeout <= 0 || cfg.InitTimeout <= 0 || cfg.MaxUses == 0 {
		return nil, errors.New("invalid WASM pool configuration")
	}
	if cfg.InstanceBytes > b.limit || uint64(cfg.MinIdle) > b.limit/cfg.InstanceBytes {
		return nil, ErrCapacity
	}
	f := code.ExportedFunctions()["vmcp_reset"]
	if f == nil || len(f.ParamTypes()) != 0 || len(f.ResultTypes()) != 1 || f.ResultTypes()[0] != api.ValueTypeI32 || code.ExportedMemories()["memory"] == nil {
		b.event(parent, "invalid_reset_export")
		return nil, ErrReset
	}

	ctx, cancel := context.WithCancel(context.Background())
	p := &Pool{
		plugin: plugin, cfg: cfg, budget: b, runtime: r, code: code,
		life: ctx, cancel: cancel, wake: make(chan struct{}, 1),
		live: make(map[*instance]struct{}),
	}
	if err := b.attach(p); err != nil {
		cancel()
		return nil, err
	}
	if err := p.probe(parent); err != nil {
		b.event(parent, "prepare_failed")
		p.Close()
		return nil, err
	}
	p.wg.Go(p.maintain)
	return p, nil
}

func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.counts
	if p.life.Err() == nil {
		s.MinIdle = p.cfg.MinIdle
	} else {
		s.Draining = 1
	}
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

// Retire stops admission and refill, releasing the warm target and idle
// modules without waiting for borrowed instances. Close must still be called.
func (p *Pool) Retire() {
	p.retired.Do(func() {
		p.mu.Lock()
		p.cancel()
		idle := p.idle
		p.idle = nil
		p.mu.Unlock()
		p.budget.floor.Add(-(uint64(p.cfg.MinIdle) * p.cfg.InstanceBytes))
		for _, i := range idle {
			p.drop(i)
		}
	})
}

// Close joins all host callbacks before detaching the budget and allowing
// the caller to release shared compiled code.
func (p *Pool) Close() {
	p.Retire()
	p.closed.Do(func() { p.wg.Wait(); p.budget.detach(p) })
}

func (p *Pool) drop(i *instance) {
	_ = i.m.Close(context.Background())
	p.mu.Lock()
	delete(p.live, i)
	p.budget.used.Add(-p.cfg.InstanceBytes)
	p.mu.Unlock()
}

type creationReason uint8

const (
	onDemand creationReason = iota
	refill
	verification
)

func (p *Pool) instantiate(ctx context.Context, reason creationReason) (*instance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !p.budget.reserve(ctx, p) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if reason == refill {
			p.counts.RefillBlocked++
		} else {
			p.counts.Rejected++
		}
		p.mu.Unlock()
		return nil, ErrCapacity
	}
	p.mu.Lock()
	p.counts.Creating++
	p.mu.Unlock()
	// Initialization never inherits a request's host callbacks or credentials.
	init, cancel := context.WithTimeout(p.life, p.cfg.InitTimeout)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	m, err := p.runtime.InstantiateModule(init, p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil && ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	}
	var i *instance
	if err == nil && (init.Err() != nil || ctx.Err() != nil) {
		err = errors.Join(init.Err(), ctx.Err())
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
	if reason != verification {
		p.counts.Created++
	}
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
			return p.instantiate(ctx, onDemand)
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
	start := time.Now()
	i, err := p.borrow(ctx)
	record(ctx, p.budget.metrics.checkout, start)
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
	if err := p.reset(p.life, i); err != nil {
		p.mu.Lock()
		p.counts.ResetFailures++
		p.mu.Unlock()
		p.budget.event(p.life, "reset_failed")
		p.drop(i)
		return
	}
	p.park(i)
}

// A disposable probe consumes the same budget as traffic. Never serve a
// caller with the probe, even on success. No request values reach the guest.
func (p *Pool) probe(ctx context.Context) error {
	i, err := p.instantiate(ctx, verification)
	if err != nil {
		return err
	}
	defer p.drop(i)

	if err = p.reset(ctx, i); err != nil {
		return err
	}
	if p.cfg.MinIdle > 0 && uint64(i.m.Memory().Size()) > p.cfg.RetainBytes {
		return errors.New("WASM initial memory exceeds retention limit for minIdle")
	}
	return ctx.Err()
}

func (p *Pool) reset(parent context.Context, i *instance) error {
	defer record(parent, p.budget.metrics.reset, time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), p.cfg.ResetTimeout)
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	defer cancel()
	result, err := i.reset.Call(ctx)
	if err != nil || ctx.Err() != nil || len(result) != 1 || result[0] != 0 || i.m.IsClosed() {
		return errors.Join(ErrReset, parent.Err(), ctx.Err(), err)
	}
	return nil
}

func (p *Pool) park(i *instance) bool {
	size := uint64(i.m.Memory().Size())
	p.mu.Lock()
	if p.life.Err() != nil {
		p.mu.Unlock()
		p.drop(i)
		return false
	}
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
			i, err := p.instantiate(p.life, refill)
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
