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
	code, err := compile(ctx, p, l.MemoryMiB)
	if err != nil {
		return nil, err
	}
	return bindHost(code, p, l, idleMemory), nil
}

func bindHost(code *moduleCode, p contract.Package, l Limits, idle chan []byte) *Host {
	h := &Host{moduleCode: code, idle: idle, limits: l, allowed: map[string]bool{}}
	for _, n := range p.Manifest.Dependencies {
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
	if _, err := r.NewHostModuleBuilder("vmcp_c0").NewFunctionBuilder().WithFunc(exchange).Export("exchange").Instantiate(ctx); err != nil {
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

type key struct{}
type invocation struct {
	h             *Host
	input, output json.RawMessage
	target        Target
	calls, bytes  int
	started       bool
	err           error
}

func (h *Host) Run(ctx context.Context, input json.RawMessage, target Target) (json.RawMessage, error) {
	if !json.Valid(input) || target == nil {
		return nil, errors.New("invalid input or target")
	}
	ctx, cancel := context.WithTimeout(ctx, h.limits.Timeout)
	defer cancel()
	s := &invocation{h: h, input: input, target: target}
	ctx = context.WithValue(ctx, key{}, s)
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
	return s.execute(ctx, m.ExportedFunction("run"))
}

func (h *Host) instantiate(ctx context.Context) (api.Module, error) {
	return h.r.InstantiateModule(ctx, h.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
}

func (s *invocation) execute(ctx context.Context, run api.Function) (json.RawMessage, error) {
	_, err := run.Call(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.err != nil {
		return nil, s.err
	}
	if err != nil {
		return nil, err
	}
	if s.output == nil {
		return nil, errors.New("missing result")
	}
	return s.output, nil
}

// Only one guest thread enters exchange. Parallel targets never touch guest memory.
func exchange(ctx context.Context, m api.Module, op, ptr, n, out, capacity uint32) uint32 {
	s := ctx.Value(key{}).(*invocation)
	if s.err != nil {
		return ^uint32(0)
	}
	result, err := s.handle(ctx, m.Memory(), op, ptr, n, out, capacity)
	if err != nil {
		s.err = err
		return ^uint32(0)
	}
	return result
}
func (s *invocation) handle(ctx context.Context, mem api.Memory, op, ptr, n, out, capacity uint32) (uint32, error) {
	bad := errors.New("invalid exchange or byte budget exceeded")
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if s.output != nil || n > contract.MaxMessage || capacity > contract.MaxMessage {
		return 0, bad
	}
	b, ok := mem.Read(ptr, n)
	if !ok {
		return 0, bad
	}
	if _, ok = mem.Read(out, capacity); !ok {
		return 0, bad
	}
	s.bytes += len(b)
	if s.bytes > s.h.limits.Bytes {
		return 0, bad
	}
	var reply []byte
	switch {
	case op == 0 && !s.started && n == 0:
		s.started = true
		reply = s.input
	case op == 1 && s.started:
		var calls []contract.Call
		if err := contract.Decode(b, &calls); err != nil {
			return 0, err
		}
		results, err := s.batch(ctx, calls)
		if err != nil {
			return 0, err
		}
		reply, err = json.Marshal(results)
		if err != nil {
			return 0, err
		}
	case op == 2 && s.started && json.Valid(b):
		s.output = append([]byte(nil), b...)
		return 0, nil
	default:
		return 0, bad
	}
	s.bytes += len(reply)
	if s.bytes > s.h.limits.Bytes || len(reply) > int(capacity) || !mem.Write(out, reply) {
		return 0, bad
	}
	return uint32(len(reply)), nil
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
	remaining.Store(int64(s.h.limits.Bytes - s.bytes))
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
