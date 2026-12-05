package wasmworker

import (
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/plugins"
)

// Exclusive checkout per instance. Each parking interval has a unique record
// so a late timer cannot retire an instance after another checkout.
type parked struct {
	r     *reactor
	until time.Time
	timer *time.Timer
}
type pool struct {
	limits          plugins.Pool
	admitted, slots chan struct{}
	mu              sync.Mutex
	idle            map[*parked]struct{}
}

func newPool(l plugins.Pool) *pool {
	return &pool{limits: l, admitted: make(chan struct{}, l.Instances+l.Waiting), slots: make(chan struct{}, l.Instances), idle: map[*parked]struct{}{}}
}
func (p *pool) take() *reactor {
	p.mu.Lock()
	defer p.mu.Unlock()
	for e := range p.idle {
		delete(p.idle, e)
		e.timer.Stop()
		if time.Now().Before(e.until) && !e.r.module.IsClosed() {
			return e.r
		}
		e.r.close()
	}
	return nil
}
func (p *pool) put(r *reactor) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	expiry := r.born.Add(time.Duration(p.limits.LifetimeSeconds) * time.Second)
	if r.uses >= p.limits.Uses || !now.Before(expiry) {
		r.close()
		return
	}
	delay := min(time.Duration(p.limits.IdleSeconds)*time.Second, expiry.Sub(now))
	e := &parked{r: r, until: now.Add(delay)}
	p.idle[e] = struct{}{}
	e.timer = time.AfterFunc(delay, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.idle[e]; ok {
			delete(p.idle, e)
			r.close()
		}
	})
}

// Called after all active leases have returned.
func (p *pool) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for e := range p.idle {
		delete(p.idle, e)
		e.timer.Stop()
		e.r.close()
	}
}
