package composite

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/bishoku/vmcp/experiments/composite/contract"
	"github.com/tetratelabs/wazero/api"
)

// PoolOptions are host policy. A package cannot select pooled execution.
// Each Host belongs to exactly one immutable publication and policy revision.
// Never index a Host by artifact digest alone.
type PoolOptions struct {
	MaxInstances int
	MaxWaiting   int
	MaxUses      int
	IdleTimeout  time.Duration
	Lifetime     time.Duration
}

// NewPooled opts into persistent guest state across callers. SourceCheck is an
// unsigned developer declaration. The operator must trust the reviewed build.
func NewPooled(ctx context.Context, p contract.Package, l Limits, o PoolOptions) (*Host, error) {
	if err := validatePool(p, o); err != nil {
		return nil, err
	}
	h, err := New(ctx, p, l)
	if err != nil {
		return nil, err
	}
	h.enablePool(o)
	return h, nil
}

func validatePool(p contract.Package, o PoolOptions) error {
	if p.SourceCheck != contract.StatelessProfile {
		return errors.New("pooled execution requires a checked build")
	}
	if o.MaxInstances < 1 || o.MaxInstances > 256 || o.MaxWaiting < 0 || o.MaxWaiting > 4096 || o.MaxUses < 1 || o.IdleTimeout <= 0 || o.Lifetime <= 0 {
		return errors.New("invalid pool limits")
	}
	return nil
}

func (h *Host) enablePool(o PoolOptions) {
	lifetime, cancel := context.WithCancel(context.Background())
	h.pool = &reactorPool{options: o, admission: make(chan struct{}, o.MaxInstances+o.MaxWaiting), slots: make(chan struct{}, o.MaxInstances), ctx: lifetime, cancel: cancel}
}

type reactor struct {
	module  api.Module
	run     api.Function
	expires time.Time
	uses    int
}

func (r *reactor) close() { _ = r.module.Close(context.Background()) }

type parked struct {
	r     *reactor
	until time.Time
	timer *time.Timer
}
type reactorPool struct {
	options   PoolOptions
	admission chan struct{}
	slots     chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	idle      []*parked
	active    sync.WaitGroup
}

func (p *reactorPool) take() *reactor {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.idle) > 0 {
		i := len(p.idle) - 1
		e := p.idle[i]
		p.idle[i] = nil
		p.idle = p.idle[:i]
		e.timer.Stop()
		if time.Now().Before(e.until) && !e.r.module.IsClosed() {
			return e.r
		}
		e.r.close()
	}
	return nil
}

func (p *reactorPool) put(r *reactor) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || r.module.IsClosed() || r.uses >= p.options.MaxUses || !time.Now().Before(r.expires) {
		r.close()
		return
	}
	until := time.Now().Add(p.options.IdleTimeout)
	if r.expires.Before(until) {
		until = r.expires
	}
	// A timer may already be waiting on mu when checkout stops it. Match the
	// parking record so a stale callback cannot retire a later lease.
	e := &parked{r: r, until: until}
	p.idle = append(p.idle, e)
	e.timer = time.AfterFunc(time.Until(until), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		for i, current := range p.idle {
			if current != e {
				continue
			}
			last := len(p.idle) - 1
			p.idle[i] = p.idle[last]
			p.idle[last] = nil
			p.idle = p.idle[:last]
			r.close()
			return
		}
	})
}

func (p *reactorPool) close() {
	p.mu.Lock()
	p.cancel()
	for _, e := range p.idle {
		e.timer.Stop()
		e.r.close()
	}
	p.idle = nil
	p.mu.Unlock()
	p.active.Wait()
}

var ErrPoolBusy = errors.New("reactor pool at capacity")

func (p *reactorPool) invoke(ctx context.Context, s *invocation) ([]byte, error) {
	select {
	case p.admission <- struct{}{}:
		defer func() { <-p.admission }()
	default:
		return nil, ErrPoolBusy
	}
	// Waiting consumes the same deadline as guest execution and target calls.
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, p.ctx.Err()
	case p.slots <- struct{}{}:
	}
	defer func() { <-p.slots }()
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, p.ctx.Err()
	}
	p.active.Add(1)
	p.mu.Unlock()
	defer p.active.Done()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	defer cancel()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r := p.take()
	if r == nil {
		m, err := s.h.instantiate(ctx)
		if err != nil {
			return nil, err
		}
		r = &reactor{module: m, run: m.ExportedFunction(s.h.entry), expires: time.Now().Add(p.options.Lifetime)}
	}
	healthy := false
	defer func() {
		if healthy {
			p.put(r)
		} else {
			r.close()
		}
	}()
	r.uses++
	result, err := s.Execute(ctx, r.run)
	if err != nil {
		return nil, err
	}
	if p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	healthy = true
	return result, nil
}
