package wasmpool

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const page = 65536

// A real reactor with one memory page and an interchangeable reset body.
// No external compiler or plugin fixture is needed by the race suite.
func reactor(t *testing.T, body ...byte) (wazero.Runtime, wazero.CompiledModule) {
	t.Helper()
	r := wazero.NewRuntimeWithConfig(t.Context(), wazero.NewRuntimeConfig().WithMemoryLimitPages(4).WithCloseOnContextDone(true))
	t.Cleanup(func() { r.Close(context.Background()) })
	wasm := []byte("\x00asm\x01\x00\x00\x00" +
		"\x01\x05\x01\x60\x00\x01\x7f" + // () -> i32
		"\x03\x02\x01\x00" +
		"\x05\x03\x01\x00\x01" +
		"\x07\x17\x02\x06memory\x02\x00\x0avmcp_reset\x00\x00")
	wasm = append(wasm, 10, byte(len(body)+4), 1, byte(len(body)+2), 0)
	wasm = append(wasm, body...)
	code, err := r.CompileModule(t.Context(), append(wasm, 11))
	if err != nil {
		t.Fatal(err)
	}
	return r, code
}
func config() Config {
	return Config{IdleTimeout: 50 * time.Millisecond, Lifetime: time.Minute, ResetTimeout: 50 * time.Millisecond, InitTimeout: time.Second, MaxUses: 100, InstanceBytes: 4 * page, RetainBytes: page}
}
func start(t *testing.T, c Config, b *Budget, body ...byte) *Pool {
	t.Helper()
	if len(body) == 0 {
		body = []byte{0x41, 0}
	}
	r, m := reactor(t, body...)
	p, err := New(c, b, r, m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}
func wait(t *testing.T, p *Pool, ok func(Stats) bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if ok(p.Stats()) {
			return
		}
	}
	t.Fatalf("unexpected pool %+v", p.Stats())
}
func noop(context.Context, api.Module) error { return nil }
func TestWarmFloorAndBurst(t *testing.T) {
	c := config()
	c.MinIdle = 2
	b := &Budget{Limit: 12 * page}
	p := start(t, c, b)
	wait(t, p, func(s Stats) bool { return s.Idle == 2 && s.IdleBytes == 2*page })
	err := p.Run(t.Context(), func(ctx context.Context, first api.Module) error {
		wait(t, p, func(s Stats) bool { return s.Idle == 2 && s.Active == 1 && s.ReservedBytes == 12*page })
		return p.Run(ctx, func(ctx context.Context, second api.Module) error {
			if first == second {
				t.Fatal("concurrent reuse")
			}
			wait(t, p, func(s Stats) bool { return s.Deficit == 1 && s.RefillBlocked > 0 })
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, p, func(s Stats) bool { return s.Idle == 2 && s.Expired == 1 && s.Reused == 2 && b.Reserved() == 8*page })
	p.Close()
	if b.Reserved() != 0 || !errors.Is(p.Run(t.Context(), noop), ErrClosed) {
		t.Fatal(p.Stats())
	}
}
func TestSharedBudgetAndRecovery(t *testing.T) {
	b := &Budget{Limit: 4 * page}
	busy := config()
	busy.IdleTimeout = time.Minute
	p := start(t, busy, b)
	if err := p.Run(t.Context(), noop); err != nil {
		t.Fatal(err)
	}
	c := config()
	c.MinIdle = 1
	q := start(t, c, b)
	wait(t, q, func(s Stats) bool { return s.RefillBlocked > 0 })
	if !errors.Is(q.Run(t.Context(), noop), ErrCapacity) || q.Stats().Rejected != 1 {
		t.Fatal(q.Stats())
	}
	p.Close()
	wait(t, q, func(s Stats) bool { return s.Idle == 1 && s.Deficit == 0 })
}
func TestRetirement(t *testing.T) {
	b := &Budget{Limit: 8 * page}
	c := config()
	c.MaxUses = 2
	p := start(t, c, b)
	for range 2 {
		if err := p.Run(t.Context(), noop); err != nil {
			t.Fatal(err)
		}
	}
	if s := p.Stats(); s.Created != 1 || s.Reused != 1 || s.Expired != 1 || s.Idle != 0 {
		t.Fatal(s)
	}
	if err := p.Run(t.Context(), func(_ context.Context, m api.Module) error { m.Memory().Grow(1); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := p.Run(t.Context(), func(context.Context, api.Module) error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s := p.Stats(); s.Oversized != 1 || s.FailedCalls != 1 || b.Reserved() != 0 {
		t.Fatal(s)
	}
}
func TestBadResetRetiresWithoutReplaying(t *testing.T) {
	for name, body := range map[string][]byte{"status": {0x41, 1}, "trap": {0}, "timeout": {3, 0x40, 0x0c, 0, 11, 0x41, 0}} {
		t.Run(name, func(t *testing.T) {
			b := &Budget{Limit: 4 * page}
			p := start(t, config(), b, body...)
			if err := p.Run(t.Context(), noop); err != nil {
				t.Fatal(err)
			}
			if s := p.Stats(); s.ResetFailures != 1 || s.Idle != 0 || b.Reserved() != 0 {
				t.Fatal(s)
			}
		})
	}
}
func TestCloseCancelsAndDrains(t *testing.T) {
	b := &Budget{Limit: 4 * page}
	p := start(t, config(), b)
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- p.Run(t.Context(), func(ctx context.Context, _ api.Module) error { close(started); <-ctx.Done(); return ctx.Err() })
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("not started")
	}
	p.Close()
	if !errors.Is(<-done, context.Canceled) || b.Reserved() != 0 {
		t.Fatal(p.Stats())
	}
}

func TestAggregateWarmTarget(t *testing.T) {
	c := config()
	c.MinIdle = 1
	b := &Budget{Limit: 4 * page}
	p := start(t, c, b)
	r, m := reactor(t, 0x41, 0)
	if q, err := New(c, b, r, m); err == nil {
		q.Close()
		t.Fatal("impossible combined warm target accepted")
	}
	if b.WarmTarget() != b.Limit {
		t.Fatal(b.WarmTarget())
	}
	p.Close()
	p.Close()
	if b.WarmTarget() != 0 || b.Reserved() != 0 {
		t.Fatal("budget leaked")
	}
}

func TestLifetimeReplacesWarmInstance(t *testing.T) {
	c := config()
	c.MinIdle = 1
	c.Lifetime = 40 * time.Millisecond
	p := start(t, c, &Budget{Limit: 8 * page})
	wait(t, p, func(s Stats) bool { return s.Expired > 0 && s.Created >= 2 && s.Idle == 1 })
}

// Hold the entire warm set concurrently. Refill must replace it before any
// caller returns, without sharing a module or overshooting the byte budget.
func TestConcurrentBurst(t *testing.T) {
	const n = 8
	c := config()
	c.MinIdle = n
	c.IdleTimeout = time.Minute
	b := &Budget{Limit: 2 * n * c.InstanceBytes}
	p := start(t, c, b)
	release, finish := context.WithCancel(t.Context())
	defer finish()
	started := make(chan api.Module, n)
	done := make(chan error, n)
	wait(t, p, func(s Stats) bool { return s.Idle == n })
	for range n {
		go func() {
			err := p.Run(t.Context(), func(ctx context.Context, m api.Module) error {
				started <- m
				select {
				case <-release.Done():
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			done <- err
		}()
	}
	seen := map[api.Module]bool{}
	for range n {
		select {
		case m := <-started:
			if seen[m] {
				t.Fatal("instance lent twice")
			}
			seen[m] = true
		case <-time.After(3 * time.Second):
			t.Fatal("burst did not start")
		}
	}
	wait(t, p, func(s Stats) bool {
		return s.Active == n && s.Idle == n && s.Deficit == 0 && s.ReservedBytes == b.Limit
	})
	finish()
	for range n {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestResetRunsBeforeReuse(t *testing.T) {
	// vmcp_reset writes zero at offset 0 and returns success.
	p := start(t, config(), &Budget{Limit: 4 * page}, 0x41, 0, 0x41, 0, 0x3a, 0, 0, 0x41, 0)
	for range 2 {
		if err := p.Run(t.Context(), func(_ context.Context, m api.Module) error {
			if v, ok := m.Memory().ReadByte(0); !ok || v != 0 {
				t.Fatal("previous request survived reset")
			}
			if !m.Memory().WriteByte(0, 42) {
				t.Fatal("write")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if p.Stats().Reused != 1 {
		t.Fatal(p.Stats())
	}
}
