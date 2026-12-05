package composite

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/bishoku/vmcp/experiments/composite/contract"
)

// Worker is the in-process admission controller for one dedicated worker pod.
// Construct exactly one per process. Transport and OS isolation are external.
type WorkerLimits struct {
	Hosts, Active, Waiting, TargetParallel int
	LinearMiB                              uint32
}

func PilotLimits() WorkerLimits {
	return WorkerLimits{Hosts: 2, Active: 1, Waiting: 8, TargetParallel: 2, LinearMiB: 128}
}

var ErrWorkerBusy = errors.New("worker capacity exhausted")

type Worker struct {
	limits                    WorkerLimits
	compile, active, admitted chan struct{}
	idle                      chan []byte
	mu                        sync.Mutex
	hosts                     int
	reserved                  uint64
}

func NewWorker(l WorkerLimits) (*Worker, error) {
	if l.Hosts < 1 || l.Active < 1 || l.Active > 256 || l.Waiting < 0 || l.Waiting > 4096 || l.TargetParallel < 1 || l.LinearMiB == 0 {
		return nil, errors.New("invalid worker limits")
	}
	return &Worker{limits: l, compile: make(chan struct{}, 1), active: make(chan struct{}, l.Active), admitted: make(chan struct{}, l.Active+l.Waiting), idle: make(chan []byte, 1)}, nil
}

// Publication owns a reservation until Close drains all calls, including when
// every reactor is idle. Never share a publication across authorization scopes.
type Publication struct {
	worker  *Worker
	memory  uint64
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	host    *Host
	running sync.WaitGroup
	once    sync.Once
	err     error
}

// Open reserves worst-case linear memory before compilation. Isolated calls
// can occupy all active slots. A pool can retain every configured instance.
func (w *Worker) Open(ctx context.Context, p contract.Package, l Limits, pool *PoolOptions) (*Publication, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if l.Parallel > w.limits.TargetParallel {
		return nil, errors.New("target parallelism exceeds worker limit")
	}
	slots := w.limits.Active
	if pool != nil {
		slots = pool.MaxInstances
		if slots < 1 || slots > w.limits.Active {
			return nil, errors.New("pool size exceeds worker concurrency")
		}
	}
	memory := uint64(slots) * uint64(l.MemoryMiB)
	if memory > uint64(w.limits.LinearMiB) {
		return nil, errors.New("publication exceeds worker memory budget")
	}
	select {
	case w.compile <- struct{}{}:
		defer func() { <-w.compile }()
	default:
		return nil, ErrWorkerBusy
	}
	w.mu.Lock()
	if w.hosts >= w.limits.Hosts || w.reserved+memory > uint64(w.limits.LinearMiB) {
		w.mu.Unlock()
		return nil, ErrWorkerBusy
	}
	w.hosts++
	w.reserved += memory
	w.mu.Unlock()
	var h *Host
	var err error
	if pool == nil {
		h, err = New(ctx, p, l)
	} else {
		h, err = NewPooled(ctx, p, l, *pool)
	}
	if err != nil {
		w.release(memory)
		return nil, err
	}
	h.idle = w.idle
	life, cancel := context.WithCancel(context.Background())
	return &Publication{worker: w, host: h, memory: memory, ctx: life, cancel: cancel}, nil
}

func (w *Worker) release(memory uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hosts--
	w.reserved -= memory
}

func (p *Publication) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		p.cancel()
		h := p.host
		p.host = nil
		p.mu.Unlock()
		p.running.Wait()
		p.err = h.Close(context.Background())
		p.worker.release(p.memory)
	})
	return p.err
}

func (p *Publication) Run(ctx context.Context, in json.RawMessage, target Target) (json.RawMessage, error) {
	p.mu.Lock()
	h := p.host
	if h == nil {
		p.mu.Unlock()
		return nil, context.Canceled
	}
	p.running.Add(1)
	p.mu.Unlock()
	defer p.running.Done()
	if len(in) > contract.MaxMessage || len(in) > h.limits.Bytes {
		return nil, errors.New("oversize invocation input")
	}
	w := p.worker
	select {
	case w.admitted <- struct{}{}:
		defer func() { <-w.admitted }()
	default:
		return nil, ErrWorkerBusy
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Timeout)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case w.active <- struct{}{}:
		defer func() { <-w.active }()
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	out, err := h.Run(ctx, in, target)
	if p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	return out, err
}
