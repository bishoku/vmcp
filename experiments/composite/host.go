// Package composite is an isolated experiment. It has no production route.
package composite

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bishoku/vmcp/experiments/composite/contract"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

type Limits struct {
	MemoryMiB              uint32
	Calls, Parallel, Bytes int
	Timeout                time.Duration
}
type Target func(context.Context, contract.Call) (json.RawMessage, error)
type moduleCode struct {
	r        wazero.Runtime
	compiled wazero.CompiledModule
}

type Host struct {
	*moduleCode
	limits  Limits
	entry   string
	allowed map[string]bool
	idle    chan []byte
	pool    *reactorPool
}

func validateLimits(l Limits) error {
	if l.MemoryMiB < 1 || l.MemoryMiB > 256 || l.Calls < 1 || l.Calls > 64 || l.Parallel < 1 || l.Parallel > l.Calls || l.Bytes < 1 || l.Bytes > 16<<20 || l.Timeout <= 0 || l.Timeout > time.Minute {
		return errors.New("invalid experiment limits")
	}
	return nil
}

func New(ctx context.Context, p contract.Package, l Limits) (*Host, error) {
	if err := validateLimits(l); err != nil {
		return nil, err
	}
	tool, err := p.Manifest.Select(p.SelectedTool)
	if err != nil {
		return nil, err
	}
	code, err := compile(ctx, p, l.MemoryMiB)
	if err != nil {
		return nil, err
	}
	return bindHost(code, tool, l, idleMemory), nil
}

func bindHost(code *moduleCode, tool contract.Tool, l Limits, idle chan []byte) *Host {
	h := &Host{entry: tool.Entry(), moduleCode: code, idle: idle, limits: l, allowed: map[string]bool{}}
	for _, n := range tool.Dependencies {
		h.allowed[n] = true
	}
	return h
}

func compile(ctx context.Context, p contract.Package, memoryMiB uint32) (*moduleCode, error) {
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(memoryMiB*16).WithCloseOnContextDone(true))
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		r.Close(ctx)
		return nil, err
	}
	if _, err := r.NewHostModuleBuilder("vmcp_c0").NewFunctionBuilder().WithFunc(contract.Transfer).Export("exchange").Instantiate(ctx); err != nil {
		r.Close(ctx)
		return nil, err
	}
	c, err := contract.Compile(ctx, r, p)
	if err != nil {
		r.Close(ctx)
		return nil, err
	}
	return &moduleCode{r: r, compiled: c}, nil
}

func (h *Host) Close(ctx context.Context) error {
	if h.pool != nil {
		h.pool.close()
	}
	return h.r.Close(ctx)
}

type invocation struct {
	contract.Exchange
	h      *Host
	target Target
	calls  int
}

func (h *Host) invocation(input json.RawMessage, target Target) *invocation {
	s := &invocation{h: h, target: target}
	s.Input = input
	s.Limit = h.limits.Bytes
	s.Batch = s.batch
	return s
}

func (h *Host) Run(ctx context.Context, input json.RawMessage, target Target) (json.RawMessage, error) {
	if !json.Valid(input) || target == nil {
		return nil, errors.New("invalid input or target")
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Timeout)
	defer cancel()
	s := h.invocation(input, target)
	ctx = s.Bind(ctx)
	if h.pool != nil {
		return h.pool.invoke(ctx, s)
	}
	// Anonymous fresh reactor, empty WASI environment, no mounted filesystem.
	initCtx := ctx
	if h.idle != nil {
		lease := &memoryLease{pool: h.idle}
		defer lease.release()
		initCtx = lease.bind(ctx)
	}
	m, err := h.instantiate(initCtx)
	if err != nil {
		return nil, err
	}
	defer m.Close(context.Background())
	return s.Execute(ctx, m.ExportedFunction(h.entry))
}

func (h *Host) instantiate(ctx context.Context) (api.Module, error) {
	return h.r.InstantiateModule(ctx, h.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
}

func (s *invocation) batch(ctx context.Context, calls []contract.Call) ([]json.RawMessage, error) {
	if len(calls) == 0 || len(calls) > s.h.limits.Calls-s.calls {
		return nil, errors.New("call budget exceeded")
	}
	for _, c := range calls {
		if !s.h.allowed[c.Name] || !json.Valid(c.Args) {
			return nil, errors.New("invalid dependency or arguments")
		}
	}
	s.calls += len(calls)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	results := make([]json.RawMessage, len(calls))
	var wg sync.WaitGroup
	var remaining atomic.Int64
	remaining.Store(int64(s.h.limits.Bytes - s.BytesUsed))
	slots := make(chan struct{}, s.h.limits.Parallel)
	for i, c := range calls {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, context.Cause(ctx)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			b, err := s.target(ctx, c)
			if err != nil {
				cancel(err)
				return
			}
			if len(b) > contract.MaxMessage || !json.Valid(b) {
				cancel(errors.New("invalid target result"))
				return
			}
			if remaining.Add(-int64(len(b))) < 0 {
				cancel(errors.New("response budget exceeded"))
				return
			}
			results[i] = b
		}()
	}
	wg.Wait()
	return results, context.Cause(ctx)
}
