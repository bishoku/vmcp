package composite

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tetratelabs/wazero"
)

func TestMemoryLease(t *testing.T) {
	pool := make(chan []byte, 1)
	l := &memoryLease{pool: pool, max: 1024}
	b := l.Reallocate(128)
	b[0] = 11
	b = l.Reallocate(512)
	b[511] = 99
	if b[0] != 11 || l.Reallocate(1025) != nil {
		t.Fatal("growth or maximum")
	}
	l.Free()
	if len(pool) != 0 {
		t.Fatal("early reuse during cancellation")
	}
	l.release()
	next := &memoryLease{pool: pool, buf: <-pool, max: 512}
	if len(next.buf) != 0 || cap(next.buf) < 512 {
		t.Fatal("buffer not retained")
	}
	next.Reallocate(32)
	for _, v := range next.Reallocate(512) {
		if v != 0 {
			t.Fatal("stale byte exposed by growth")
		}
	}
	next.release()
	l.Reallocate(128)
	l.release()
	if len(pool) != 1 {
		t.Fatal("idle limit")
	}
	<-pool
	l.buf = make([]byte, maxIdleBuffer+1)
	l.release()
	if len(pool) != 0 {
		t.Fatal("oversize buffer retained")
	}
}

// Deliberately unsafe control. Only tests may keep a live reactor across calls.
// Even with a new host context and serialized execution the second caller
// observes the first caller's global state.
func sharedRunner(t testing.TB, h *Host) func(json.RawMessage) (json.RawMessage, error) {
	t.Helper()
	m, err := h.r.InstantiateModule(t.Context(), h.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close(context.Background()) })
	run := m.ExportedFunction("run")
	return func(in json.RawMessage) (json.RawMessage, error) {
		ctx, cancel := context.WithTimeout(t.Context(), h.limits.Timeout)
		defer cancel()
		s := &invocation{h: h, input: in, target: mock(true)}
		_, err := run.Call(context.WithValue(ctx, key{}, s))
		if err != nil {
			return nil, err
		}
		return s.output, s.err
	}
}
func TestLiveReuseCarriesState(t *testing.T) {
	h := host(t, probe(t), limits())
	run := sharedRunner(t, h)
	for _, want := range []string{"0", "1"} {
		got, err := run([]byte(`"ok"`))
		if err != nil || string(got) != want {
			t.Fatal(string(got), err)
		}
	}
	// Synthetic caller B can recover caller A's input, even after replacing
	// the entire host-side invocation context.
	if _, err := run([]byte(`"write-A"`)); err != nil {
		t.Fatal(err)
	}
	if got, err := run([]byte(`"read-B"`)); err != nil || string(got) != `"write-A"` {
		t.Fatal(string(got), err)
	}
	h.idle = make(chan []byte, 1)
	for _, in := range []string{`"write-A"`, `"read-B"`} {
		got, err := h.Run(t.Context(), []byte(in), mock(true))
		if err != nil || in == `"read-B"` && string(got) != in {
			t.Fatal(string(got), err)
		}
		if len(h.idle) != 1 {
			t.Fatal("expected recycled backing memory")
		}
	}
}

func BenchmarkLifecycle(b *testing.B) {
	p := example(b)
	h := host(b, p, limits())
	for _, mode := range []string{"fresh", "cleared", "liveUnsafe"} {
		b.Run(mode, func(b *testing.B) {
			h.idle = idleMemory
			if mode == "fresh" {
				h.idle = nil
			}
			run := func(in json.RawMessage) (json.RawMessage, error) { return h.Run(b.Context(), in, mock(true)) }
			if mode == "liveUnsafe" {
				run = sharedRunner(b, h)
			}
			check := func() {
				out, err := run(input)
				if err != nil || string(out) != `{"orders":2,"overdue":7,"risk":"high"}` {
					b.Fatal(string(out), err)
				}
			}
			check()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				check()
			}
		})
	}
}
