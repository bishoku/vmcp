package contract

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Reactor is exclusive to one caller at a time. The WASI sleep callback
// has no context parameter. Bind only the current phase's cancellation
// signal while guest code runs, and never keep request state while idle.
type Reactor struct {
	module api.Module
	reset  api.Function
	done   <-chan struct{}
}

func Instantiate(ctx context.Context, r wazero.Runtime, code wazero.CompiledModule) (*Reactor, error) {
	guest := &Reactor{done: ctx.Done()}
	defer func() { guest.done = nil }()
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize").
		WithRandSource(rand.Reader).WithSysWalltime().WithSysNanotime().WithNanosleep(guest.sleep)
	m, err := r.InstantiateModule(ctx, code, cfg)
	if err != nil {
		return nil, err
	}
	guest.module = m
	guest.reset = m.ExportedFunction("vmcp_reset")
	if guest.reset == nil || ctx.Err() != nil || m.IsClosed() {
		_ = m.Close(context.Background())
		return nil, errors.Join(errors.New("reactor initialization failed"), ctx.Err())
	}
	return guest, nil
}

func (g *Reactor) sleep(ns int64) {
	timer := time.NewTimer(time.Duration(ns))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-g.done:
	}
}

func (g *Reactor) Run(ctx context.Context, fn func(context.Context, api.Module) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.done = ctx.Done()
	defer func() { g.done = nil }()
	if err := fn(ctx, g.module); err != nil {
		return err
	}
	return ctx.Err()
}

func (g *Reactor) Reset(ctx context.Context) error {
	return g.Run(ctx, func(ctx context.Context, m api.Module) error {
		result, err := g.reset.Call(ctx)
		if err != nil {
			return err
		}
		if len(result) != 1 || result[0] != 0 || m.IsClosed() {
			return errors.New("invalid reset result")
		}
		return nil
	})
}

func (g *Reactor) Close(ctx context.Context) error { return g.module.Close(ctx) }
func (g *Reactor) IsClosed() bool                  { return g.module.IsClosed() }
func (g *Reactor) Memory() api.Memory              { return g.module.Memory() }
