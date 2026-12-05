package composite

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/experiments/composite/contract"
)

func options() PoolOptions {
	return PoolOptions{MaxInstances: 4, MaxWaiting: 32, MaxUses: 10000, IdleTimeout: time.Minute, Lifetime: 30 * time.Minute}
}
func pooled(t testing.TB, p contract.Package, o PoolOptions) *Host {
	t.Helper()
	h, err := NewPooled(t.Context(), p, limits(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	return h
}
func TestPoolRequiresOptIn(t *testing.T) {
	if _, err := NewPooled(t.Context(), contract.Package{}, limits(), options()); err == nil || err.Error() != "pooled execution requires a checked build" {
		t.Fatal(err)
	}
	if _, err := NewPooled(t.Context(), contract.Package{SourceCheck: contract.StatelessProfile}, limits(), PoolOptions{}); err == nil || err.Error() != "invalid pool limits" {
		t.Fatal(err)
	}
}
func TestPoolLifecycle(t *testing.T) {
	// Intentionally forge the unsigned declaration on a stateful test probe.
	// Its counter reveals reuse, retirement and accidental cross-host sharing.
	p := probe(t)
	p.SourceCheck = contract.StatelessProfile
	o := options()
	o.MaxInstances = 1
	o.MaxUses = 2
	h := pooled(t, p, o)
	call := func(h *Host, want string) {
		t.Helper()
		got, err := h.Run(t.Context(), []byte(`"ok"`), mock(true))
		if err != nil || string(got) != want {
			t.Fatal(string(got), want, err)
		}
	}
	call(h, "0")
	call(h, "1")
	call(h, "0")
	other := pooled(t, p, o)
	call(other, "0")
	// Leave ample uses so retirement on errors cannot be masked by MaxUses.
	h = pooled(t, p, options())
	call(h, "0")
	for _, in := range []string{`"denied"`, `"memory"`, `"spin"`} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		_, err := h.Run(ctx, []byte(in), mock(true))
		cancel()
		if err == nil {
			t.Fatal("expected failure", in)
		}
		call(h, "0")
	}
	for _, kind := range []string{"idle", "age"} {
		o := options()
		if kind == "idle" {
			o.IdleTimeout = 40 * time.Millisecond
		} else {
			o.Lifetime = 40 * time.Millisecond
		}
		h := pooled(t, p, o)
		call(h, "0")
		deadline := time.Now().Add(2 * time.Second)
		for {
			h.pool.mu.Lock()
			n := len(h.pool.idle)
			h.pool.mu.Unlock()
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("idle reactor retained", kind)
			}
			time.Sleep(time.Millisecond)
		}
		call(h, "0")
	}
}
func TestPoolQueueAndShutdown(t *testing.T) {
	o := options()
	o.MaxInstances = 1
	o.MaxWaiting = 1
	h := pooled(t, example(t), o)
	entered := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := h.Run(t.Context(), input, func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := h.Run(ctx, input, mock(true)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	queued := make(chan error, 1)
	go func() { _, err := h.Run(t.Context(), input, mock(true)); queued <- err }()
	deadline := time.Now().Add(time.Second)
	for len(h.pool.admission) != 2 {
		if time.Now().After(deadline) {
			t.Fatal("waiter missing")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := h.Run(t.Context(), input, mock(true)); !errors.Is(err, ErrPoolBusy) {
		t.Fatal(err)
	}
	if err := h.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-queued; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := h.Run(t.Context(), input, mock(true)); err == nil {
		t.Fatal("accepted after close")
	}
}
func TestPoolConcurrent(t *testing.T) {
	o := options()
	o.MaxInstances = 2
	h := pooled(t, example(t), o)
	var active, peak atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			due := i%2 == 0
			out, err := h.Run(t.Context(), input, func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
				if c.Name == "customer" {
					n := active.Add(1)
					for old := peak.Load(); old < n && !peak.CompareAndSwap(old, n); old = peak.Load() {
					}
					time.Sleep(3 * time.Millisecond)
					active.Add(-1)
				}
				return mock(due)(ctx, c)
			})
			want := `{"orders":2,"overdue":0}`
			if due {
				want = `{"orders":2,"overdue":7,"risk":"high"}`
			}
			if err != nil || string(out) != want {
				t.Errorf("call %d: %s %v", i, out, err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatal("expected two active instances", peak.Load())
	}
}
