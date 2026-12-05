// Package wasmworker hosts WASM reactors. The pilot worker and the embedded
// gateway prototype share compilation and per-tool exchange checks.
package wasmworker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	contract "github.com/bishoku/vmcp/core/internal/plugincontract"
	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/toolschema"
	"github.com/bishoku/vmcp/core/internal/workerwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Pilot pod limits. Package settings may narrow these bounds.
const (
	maxPublications = workerwire.PublicationLimit
	active          = 1
	waiting         = 8
	maxParallel     = 2
	linearMiB       = 128
)

type codeKey struct {
	wasm   [32]byte
	memory int
}
type code struct {
	runtime wazero.Runtime
	module  wazero.CompiledModule
	refs    int
}
type Runtime struct {
	initFailures, executionFailures, outputFailures atomic.Uint64
	capacity                                        atomic.Pointer[workerwire.Capacity]
	mu                                              sync.Mutex // preparation and last-reference release only
	modules                                         map[codeKey]*code
	count, reserved                                 int
	admitted, slots                                 chan struct{}
	idle                                            chan []byte
}

func New() *Runtime {
	return &Runtime{modules: map[codeKey]*code{}, admitted: make(chan struct{}, active+waiting), slots: make(chan struct{}, active), idle: make(chan []byte, 1)}
}

type publication struct {
	worker   *Runtime
	key      codeKey
	code     *code
	memory   int
	settings plugins.Settings
	tool     toolschema.PluginTool
	allowed  map[string]bool
	life     context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	running  sync.WaitGroup
	once     sync.Once
	closeErr error
	pool     *pool
}

func compileModule(ctx context.Context, p contract.Package, memory int) (*code, error) {
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(uint32(memory*16)).WithCloseOnContextDone(true))
	success := false
	defer func() {
		if !success {
			_ = r.Close(context.Background())
		}
	}()
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return nil, err
	}
	if _, err := r.NewHostModuleBuilder("vmcp_c0").NewFunctionBuilder().WithFunc(contract.Transfer).Export("exchange").Instantiate(ctx); err != nil {
		return nil, err
	}
	m, err := contract.Compile(ctx, r, p)
	if err != nil {
		return nil, err
	}
	if err := contract.CheckWASI(m, r.Module(wasi_snapshot_preview1.ModuleName)); err != nil {
		return nil, err
	}
	success = true
	return &code{runtime: r, module: m}, nil
}

// The pilot probes outside the invocation path. Embedded initialization
// instead runs inside the shared linear memory budget.
func compile(ctx context.Context, p contract.Package, memory int) (*code, error) {
	c, err := compileModule(ctx, p, memory)
	if err != nil {
		return nil, err
	}
	probe, err := instantiate(ctx, c.runtime, c.module)
	if err == nil {
		err = probe.Close(context.Background())
	}
	if err != nil {
		c.runtime.Close(context.Background())
		return nil, err
	}
	return c, nil
}

func (w *Runtime) Open(ctx context.Context, s workerwire.Spec, raw []byte) (workerwire.Publication, error) {
	var pkg contract.Package
	if len(raw) > contract.MaxPackage || workerwire.Digest(raw) != s.Digest || !toolschema.UnambiguousJSON(raw) || contract.Decode(raw, &pkg) != nil || pkg.Manifest.ABI != "c1" || contract.ValidateManifest(pkg) != nil {
		return nil, workerwire.ErrRejected
	}
	for _, tool := range pkg.Manifest.Tools {
		if toolschema.PluginTool(tool).Validate() != nil {
			return nil, workerwire.ErrRejected
		}
	}
	tool, err := pkg.Manifest.Select(s.Tool)
	if err != nil {
		return nil, workerwire.ErrRejected
	}
	// Scope stays at the gateway. Validate the execution settings independently.
	cfg := plugins.Configuration{Scope: "tenant", Settings: s.Settings}
	if cfg.Validate(pkg.SourceCheck, 0) != nil || s.Settings.Parallel > maxParallel {
		return nil, workerwire.ErrRejected
	}
	instances := active
	if opts := s.Settings.Pool; opts != nil {
		instances = opts.Instances
	}
	memory := instances * s.Settings.MemoryMiB
	key := codeKey{sha256.Sum256(pkg.WASM), s.Settings.MemoryMiB}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.count >= maxPublications {
		return nil, workerwire.ErrBusy
	}
	if w.reserved+memory > linearMiB {
		return nil, workerwire.ErrMemory
	}
	c := w.modules[key]
	if c == nil {
		c, err = compile(ctx, pkg, s.Settings.MemoryMiB)
		if err != nil {
			return nil, workerwire.ErrRejected
		}
		w.modules[key] = c
	} else if contract.CheckExports(c.module, pkg.Manifest) != nil {
		return nil, workerwire.ErrRejected
	}
	c.refs++
	w.count++
	w.reserved += memory
	w.publishCapacity()
	life, cancel := context.WithCancel(context.Background())
	p := &publication{worker: w, key: key, code: c, memory: memory, settings: s.Settings, tool: toolschema.PluginTool(tool), allowed: map[string]bool{}, life: life, cancel: cancel}
	for _, name := range tool.Dependencies {
		p.allowed[name] = true
	}
	if opts := s.Settings.Pool; opts != nil {
		p.pool = newPool(*opts)
	}
	return p, nil
}

func (p *publication) Close() error {
	p.once.Do(func() {
		p.mu.Lock()
		p.cancel()
		p.mu.Unlock()
		p.running.Wait()
		if p.pool != nil {
			p.pool.close()
		}
		w := p.worker
		w.mu.Lock()
		defer w.mu.Unlock()
		w.count--
		w.reserved -= p.memory
		p.code.refs--
		if p.code.refs == 0 {
			delete(w.modules, p.key)
			p.closeErr = p.code.runtime.Close(context.Background())
		}
		w.publishCapacity()
	})
	return p.closeErr
}

// Publish immutable accounting under mu. Sampling must never wait for compilation.
func (w *Runtime) publishCapacity() {
	w.capacity.Store(&workerwire.Capacity{Publications: w.count, Modules: len(w.modules), ReservedMiB: w.reserved})
}
func (w *Runtime) Capacity() workerwire.Capacity {
	var c workerwire.Capacity
	if current := w.capacity.Load(); current != nil {
		c = *current
	}
	c.PublicationLimit = maxPublications
	c.MemoryMiB = linearMiB
	c.ActiveLimit = active
	c.WaitingLimit = waiting
	c.InitFailures = w.initFailures.Load()
	c.ExecutionFailures = w.executionFailures.Load()
	c.OutputFailures = w.outputFailures.Load()
	c.Active = len(w.slots)
	c.Waiting = min(waiting, max(0, len(w.admitted)-c.Active))
	return c
}

func enter(ch chan struct{}) bool {
	select {
	case ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (p *publication) Run(ctx context.Context, input json.RawMessage, batch workerwire.Batch) (json.RawMessage, error) {
	p.mu.Lock()
	if p.life.Err() != nil {
		p.mu.Unlock()
		return nil, workerwire.ErrUnavailable
	}
	p.running.Add(1)
	p.mu.Unlock()
	defer p.running.Done()
	w := p.worker
	if !enter(w.admitted) {
		return nil, workerwire.ErrBusy
	}
	defer func() { <-w.admitted }()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.settings.TimeoutMS)*time.Millisecond)
	defer cancel()
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	if p.pool != nil {
		if !enter(p.pool.admitted) {
			return nil, workerwire.ErrBusy
		}
		defer func() { <-p.pool.admitted }()
		select {
		case p.pool.slots <- struct{}{}:
			defer func() { <-p.pool.slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case w.slots <- struct{}{}:
		defer func() { <-w.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if ctx.Err() != nil || p.life.Err() != nil || batch == nil || len(input) > contract.MaxMessage || len(input) > p.settings.Bytes || toolschema.Compile(p.tool.InputSchema).Validate(input) != nil {
		return nil, workerwire.ErrRejected
	}
	exchange := newExchange(input, batch, p.allowed, p.settings.Calls, p.settings.Bytes)
	var instance *reactor
	if p.pool != nil {
		instance = p.pool.take()
	}
	if instance == nil {
		initCtx := ctx
		if p.pool == nil {
			lease := &memoryLease{pool: w.idle}
			defer lease.release()
			initCtx = lease.bind(ctx)
		}
		// No filesystem, arguments, environment or network. Initialization has no
		// bound exchange and cannot issue a gateway step.
		m, err := instantiate(initCtx, p.code.runtime, p.code.module)
		if err != nil {
			if ctx.Err() == nil {
				w.initFailures.Add(1)
			}
			return nil, workerwire.ErrRejected
		}
		instance = &reactor{module: m, run: m.ExportedFunction("vmcp_tool_" + p.tool.Name), born: time.Now()}
	}
	healthy := false
	defer func() {
		if healthy && p.pool != nil {
			p.pool.put(instance)
		} else {
			instance.close()
		}
	}()
	instance.uses++
	out, err := exchange.Execute(exchange.Bind(ctx), instance.run)
	if ctx.Err() != nil || p.life.Err() != nil {
		return nil, workerwire.ErrRejected
	}
	if err != nil || instance.module.IsClosed() {
		w.executionFailures.Add(1)
		return nil, workerwire.ErrRejected
	}
	if p.tool.ValidateOutput(out) != nil {
		w.outputFailures.Add(1)
		return nil, workerwire.ErrRejected
	}
	healthy = true
	return out, nil
}

func instantiate(ctx context.Context, r wazero.Runtime, m wazero.CompiledModule) (api.Module, error) {
	return r.InstantiateModule(ctx, m, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
}

type reactor struct {
	module api.Module
	run    api.Function
	born   time.Time
	uses   int
}

func (r *reactor) close() { _ = r.module.Close(context.Background()) }

func newExchange(input json.RawMessage, batch workerwire.Batch, allowed map[string]bool, callsLimit, bytesLimit int) *contract.Exchange {
	remaining := callsLimit
	return &contract.Exchange{Input: input, Limit: bytesLimit, Batch: func(ctx context.Context, calls []contract.Call) ([]json.RawMessage, error) {
		if len(calls) == 0 || len(calls) > remaining {
			return nil, workerwire.ErrRejected
		}
		remaining -= len(calls)
		requests := make([]workerwire.Call, len(calls))
		for i, c := range calls {
			if !allowed[c.Name] || !json.Valid(c.Args) {
				return nil, workerwire.ErrRejected
			}
			requests[i] = workerwire.Call(c)
		}
		return batch(ctx, requests)
	}}
}
