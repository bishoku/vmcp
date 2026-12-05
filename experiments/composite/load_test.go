package composite

import (
	"context"
	"encoding/json"
	"github.com/bishoku/vmcp/experiments/composite/contract"
	"os"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"
)

// Use separate processes for RSS comparisons. The native sentinel shares the
// scheduler and GC with guest traffic. It does not exercise the gateway.
func TestLoad(t *testing.T) {
	mode := os.Getenv("VMCP_C0_LOAD")
	if mode == "" {
		t.Skip("optional process load sample")
	}
	var h *Host
	if mode == "pooled" || mode == "pooled2" {
		o := options()
		if mode == "pooled2" {
			o.MaxInstances = 2
		}
		h = pooled(t, example(t), o)
	} else {
		h = host(t, example(t), limits())
	}
	workers := 4
	switch mode {
	case "baseline":
		h.idle = nil
	case "optimized", "pooled", "pooled2":
	case "headroom":
		workers = 2
	case "native":
		workers = 0
	default:
		t.Fatal(mode)
	}
	ctx := t.Context()
	requests := 500
	if workers == 2 {
		requests = 1000
	}
	target := mock(true)
	if os.Getenv("VMCP_C0_DELAY") == "1" {
		requests = 100
		target = func(ctx context.Context, c contract.Call) (json.RawMessage, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(5 * time.Millisecond):
				return mock(true)(ctx, c)
			}
		}
	}
	samples := make([]time.Duration, workers*requests)
	sentinel := make([]time.Duration, 0, 10000)
	start := make(chan struct{})
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-start
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				before := time.Now()
				if _, err := native(ctx); err != nil {
					t.Error(err)
					return
				}
				sentinel = append(sentinel, time.Since(before))
			}
		}
	}()
	var wg sync.WaitGroup
	ready := make(chan struct{}, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.Run(ctx, input, target)
			ready <- struct{}{}
			if err != nil {
				t.Error(err)
				return
			}
			<-start
			for j := range requests {
				before := time.Now()
				out, err := h.Run(ctx, input, target)
				samples[i*requests+j] = time.Since(before)
				if err != nil || string(out) != `{"orders":2,"overdue":7,"risk":"high"}` {
					t.Error(string(out), err)
					return
				}
			}
		}()
	}
	for range workers {
		<-ready
	}
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	before := time.Now()
	close(start)
	if workers == 0 {
		time.Sleep(2 * time.Second)
	}
	wg.Wait()
	elapsed := time.Since(before)
	close(done)
	<-stopped
	runtime.ReadMemStats(&b)
	t.Logf("%s elapsed=%v calls/s=%.1f GC=%d pauses=%v allocated=%.1f MiB", mode, elapsed, float64(len(samples))/elapsed.Seconds(), b.NumGC-a.NumGC, time.Duration(b.PauseTotalNs-a.PauseTotalNs), float64(b.TotalAlloc-a.TotalAlloc)/(1<<20))
	for name, v := range map[string][]time.Duration{"native": sentinel, "guest": samples} {
		if len(v) == 0 {
			continue
		}
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
		t.Log(name, len(v), "p50/p95/p99", v[len(v)/2], v[len(v)*95/100], v[len(v)*99/100])
	}
}
