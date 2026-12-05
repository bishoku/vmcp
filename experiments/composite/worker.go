package composite

import (
	"context"
	"crypto/sha256"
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

// ABI, import modules and runtime configuration other than the page limit
// are fixed in C0. Extend this key if another compile profile is introduced.
type codeKey struct {
	digest    [sha256.Size]byte
	memoryMiB uint32
}
type sharedCode struct {
	code *moduleCode
	refs int
}

type Worker struct {
	modules                   map[codeKey]*sharedCode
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
	return &Worker{modules: make(map[codeKey]*sharedCode), limits: l, compile: make(chan struct{}, 1), active: make(chan struct{}, l.Active), admitted: make(chan struct{}, l.Active+l.Waiting), idle: make(chan []byte, 1)}, nil
}

// Publication owns a reservation until Close drains all calls, including when
// every reactor is idle. Never share a publication across authorization scopes.
type Publication struct {
	worker  *Worker
	key     codeKey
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
	if err := validateLimits(l); err != nil {
		return nil, err
	}
	if err := contract.ValidateManifest(p); err != nil {
		return nil, err
	}
	tool, err := p.Manifest.Select(p.SelectedTool)
	if err != nil {
		return nil, err
	}
	if pool != nil {
		if err := validatePool(p, *pool); err != nil {
			return nil, err
		}
	}
	w.mu.Lock()
	if w.hosts >= w.limits.Hosts || w.reserved+memory > uint64(w.limits.LinearMiB) {
		w.mu.Unlock()
		return nil, ErrWorkerBusy
	}
	w.hosts++
	w.reserved += memory
	w.mu.Unlock()
	key := codeKey{digest: sha256.Sum256(p.WASM), memoryMiB: l.MemoryMiB}
	code, err := w.acquireCode(ctx, key, p)
	if err != nil {
		w.release(memory)
		return nil, err
	}
	if err := contract.CheckExports(code.compiled, p.Manifest); err != nil {
		w.release(memory)
		_ = w.releaseCode(key)
		return nil, err
	}
	h := bindHost(code, tool, l, w.idle)
	if pool != nil {
		h.enablePool(*pool)
	}
	life, cancel := context.WithCancel(context.Background())
	return &Publication{key: key, worker: w, host: h, memory: memory, ctx: life, cancel: cancel}, nil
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
		if h.pool != nil {
			h.pool.close()
		}
		p.err = p.worker.releaseCode(p.key)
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

// Only misses wait for the single compiler. Admission bounds waiting opens.
// Recheck after taking the compiler slot so concurrent opens share the result.
func (w *Worker) retain(key codeKey) *moduleCode {
	w.mu.Lock()
	defer w.mu.Unlock()
	if entry := w.modules[key]; entry != nil {
		entry.refs++
		return entry.code
	}
	return nil
}
func (w *Worker) acquireCode(ctx context.Context, key codeKey, p contract.Package) (*moduleCode, error) {
	if code := w.retain(key); code != nil {
		return code, nil
	}
	select {
	case w.compile <- struct{}{}:
		defer func() { <-w.compile }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if code := w.retain(key); code != nil {
		return code, nil
	}
	code, err := compile(ctx, p, key.memoryMiB)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.modules[key] = &sharedCode{code: code, refs: 1}
	w.mu.Unlock()
	return code, nil
}

func (w *Worker) releaseCode(key codeKey) error {
	w.mu.Lock()
	entry := w.modules[key]
	entry.refs--
	last := entry.refs == 0
	if last {
		delete(w.modules, key)
	}
	w.mu.Unlock()
	if last {
		return entry.code.r.Close(context.Background())
	}
	return nil
}
