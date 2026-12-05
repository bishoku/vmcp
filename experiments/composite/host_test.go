package composite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/bishoku/vmcp/experiments/composite/contract"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"
)

func limits() Limits { return Limits{64, 4, 2, 1 << 20, 2 * time.Second} }
func host(t testing.TB, p contract.Package, l Limits) *Host {
	t.Helper()
	h, err := New(t.Context(), p, l)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(context.Background()) })
	return h
}
func probe(t *testing.T) contract.Package {
	path := filepath.Join(t.TempDir(), "probe.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", path, "./testdata/probe")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return contract.Package{Manifest: contract.Manifest{ABI: "c0", Name: "probe", Version: "1", Dependencies: []string{"allowed"}}, WASM: b}
}
func TestIsolation(t *testing.T) {
	p := probe(t)
	l := limits()
	l.MemoryMiB = 32
	l.Timeout = 500 * time.Millisecond
	h := host(t, p, l)
	for _, in := range []string{"ok", "pointer", "denied", "spin", "memory", "ok"} {
		t.Run(in, func(t *testing.T) {
			start := time.Now()
			out, err := h.Run(t.Context(), []byte(fmt.Sprintf("%q", in)), func(context.Context, contract.Call) (json.RawMessage, error) {
				t.Error("unexpected dispatch")
				return nil, nil
			})
			t.Log(in, time.Since(start), err)
			if in == "ok" {
				if err != nil || string(out) != "0" {
					t.Fatal(string(out), err)
				}
				return
			}
			if err == nil || out != nil {
				t.Fatal("failure hidden")
			}
			if in == "spin" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if in == "memory" && errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("expected memory trap")
			}
		})
	}
}
func TestBudgetBeforeDispatch(t *testing.T) {
	s := invocation{h: &Host{limits: limits(), allowed: map[string]bool{"a": true}}, calls: 3}
	a := contract.Call{Name: "a", Args: []byte("{}")}
	if _, err := s.batch(t.Context(), []contract.Call{a, a}); err == nil || s.calls != 3 {
		t.Fatal("batch not rejected atomically")
	}
	if _, err := s.batch(t.Context(), []contract.Call{{Name: "b", Args: a.Args}}); err == nil {
		t.Fatal("undeclared target")
	}
}
func TestSiblingCancellation(t *testing.T) {
	s := invocation{h: &Host{limits: limits(), allowed: map[string]bool{"a": true}}}
	ready := make(chan struct{})
	failure := errors.New("target failed")
	s.target = func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
		if string(c.Args) == "1" {
			close(ready)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		<-ready
		return nil, failure
	}
	_, err := s.batch(t.Context(), []contract.Call{{Name: "a", Args: []byte("1")}, {Name: "a", Args: []byte("2")}})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
func example(t testing.TB) contract.Package {
	path := os.Getenv("VMCP_C0_PACKAGE")
	if path == "" {
		t.Skip("run ./verify.sh with a vmcp-tools checkout")
	}
	p, err := contract.Read(path)
	if p.Manifest.ABI == "c1" {
		p.SelectedTool = "overview"
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func mock(due bool) Target {
	return func(_ context.Context, c contract.Call) (json.RawMessage, error) {
		if c.Name == "customer" && string(c.Args) == `{"id":"A"}` {
			return []byte(`{"account":"B"}`), nil
		}
		if string(c.Args) != `{"account":"B"}` {
			return nil, errors.New("bad account")
		}
		switch c.Name {
		case "orders":
			return []byte("2"), nil
		case "payments":
			if due {
				return []byte("7"), nil
			}
			return []byte("0"), nil
		case "risk":
			return []byte(`"high"`), nil
		}
		return nil, errors.New("unknown")
	}
}

var input = json.RawMessage(`{"id":"A"}`)

func TestExample(t *testing.T) {
	p := example(t)
	h := host(t, p, limits())
	for _, due := range []bool{true, false} {
		t.Run(fmt.Sprint(due), func(t *testing.T) {
			t.Parallel()
			var count atomic.Int32
			paid := make(chan struct{})
			out, err := h.Run(t.Context(), input, func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
				count.Add(1)
				if c.Name == "orders" {
					select {
					case <-paid:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				if c.Name == "payments" {
					close(paid)
				}
				return mock(due)(ctx, c)
			})
			want, n := `{"orders":2,"overdue":0}`, int32(3)
			if due {
				want, n = `{"orders":2,"overdue":7,"risk":"high"}`, 4
			}
			if err != nil || string(out) != want || count.Load() != n {
				t.Fatal(string(out), count.Load(), err)
			}
		})
	}
}
func TestExampleLimits(t *testing.T) {
	p := example(t)
	for _, kind := range []string{"calls", "bytes", "cancel"} {
		l := limits()
		if kind == "calls" {
			l.Calls = 3
		}
		if kind == "bytes" {
			l.Bytes = 2
		}
		h := host(t, p, l)
		ctx, cancel := context.WithCancel(t.Context())
		var n atomic.Int32
		out, err := h.Run(ctx, input, func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
			n.Add(1)
			if kind == "cancel" {
				cancel()
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return mock(true)(ctx, c)
		})
		cancel()
		if err == nil || out != nil || kind == "calls" && n.Load() != 3 || kind == "bytes" && n.Load() != 0 || kind == "cancel" && !errors.Is(err, context.Canceled) {
			t.Fatal(kind, n.Load(), err)
		}
	}
}
func TestSample(t *testing.T) {
	if os.Getenv("VMCP_C0_SAMPLE") == "" {
		t.Skip("optional local measurement")
	}
	p := example(t)
	start := time.Now()
	h := host(t, p, limits())
	t.Log("cold host", time.Since(start))
	var samples []time.Duration
	for i := 0; i < 101; i++ {
		start = time.Now()
		_, err := h.Run(t.Context(), input, mock(true))
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			samples = append(samples, time.Since(start))
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	t.Log("100 fresh instances, cached module, p50/p95/p99", samples[49], samples[94], samples[98])
}

func TestSerialLimit(t *testing.T) {
	l := limits()
	l.Parallel = 1
	s := invocation{h: &Host{limits: l, allowed: map[string]bool{"a": true}}}
	var active atomic.Int32
	s.target = func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
		if active.Add(1) != 1 {
			t.Error("parallel limit exceeded")
		}
		defer active.Add(-1)
		time.Sleep(time.Millisecond)
		return c.Args, nil
	}
	a := contract.Call{Name: "a", Args: []byte("1")}
	if _, err := s.batch(t.Context(), []contract.Call{a, a}); err != nil {
		t.Fatal(err)
	}
}
func TestRejectInvalidConfiguration(t *testing.T) {
	l := limits()
	l.Parallel = l.Calls + 1
	if _, err := New(t.Context(), contract.Package{}, l); err == nil || err.Error() != "invalid experiment limits" {
		t.Fatal(err)
	}
}

// The native reference uses the same host batch scheduler and in-memory targets.
func native(ctx context.Context) (json.RawMessage, error) {
	s := invocation{h: &Host{limits: limits(), allowed: map[string]bool{"customer": true, "orders": true, "payments": true, "risk": true}}, target: mock(true)}
	account, err := s.batch(ctx, []contract.Call{{Name: "customer", Args: input}})
	if err != nil {
		return nil, err
	}
	pair, err := s.batch(ctx, []contract.Call{{Name: "orders", Args: account[0]}, {Name: "payments", Args: account[0]}})
	if err != nil {
		return nil, err
	}
	var result struct {
		Orders  int    `json:"orders"`
		Overdue int    `json:"overdue"`
		Risk    string `json:"risk,omitempty"`
	}
	if err = json.Unmarshal(pair[0], &result.Orders); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(pair[1], &result.Overdue); err != nil {
		return nil, err
	}
	if result.Overdue > 0 {
		risk, err := s.batch(ctx, []contract.Call{{Name: "risk", Args: account[0]}})
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(risk[0], &result.Risk); err != nil {
			return nil, err
		}
	}
	return json.Marshal(result)
}
func BenchmarkOverview(b *testing.B) {
	p := example(b)
	for _, mode := range []string{"native", "wasm"} {
		b.Run(mode, func(b *testing.B) {
			run := native
			if mode == "wasm" {
				h := host(b, p, limits())
				run = func(ctx context.Context) (json.RawMessage, error) { return h.Run(ctx, input, mock(true)) }
			}
			ctx := b.Context()
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					out, err := run(ctx)
					if err != nil || string(out) != `{"orders":2,"overdue":7,"risk":"high"}` {
						b.Error(string(out), err)
						return
					}
				}
			})
		})
	}
}
