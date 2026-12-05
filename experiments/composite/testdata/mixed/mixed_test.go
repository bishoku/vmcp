package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/virtual"
	c "github.com/bishoku/vmcp/experiments/composite"
	"github.com/bishoku/vmcp/experiments/composite/contract"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This file is overlaid into core/internal/e2e only by build-mixed.sh.
func number(t *testing.T, k string, fallback int) int {
	s := os.Getenv(k)
	if s == "" {
		return fallback
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		t.Fatal(k, s)
	}
	return n
}
func cg(name string) string {
	b, err := os.ReadFile("/sys/fs/cgroup/" + name)
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(string(b))
}
func usage(t *testing.T, label string) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("resources %s heapMiB=%.1f gc=%d current=%s peak=%s cpu=%s", label, float64(m.HeapAlloc)/(1<<20), m.NumGC, cg("memory.current"), cg("memory.peak"), strings.ReplaceAll(cg("cpu.stat"), "\n", " "))
}
func guest(t *testing.T) *c.Host {
	p, err := contract.Read(os.Getenv("VMCP_C0_PACKAGE"))
	if p.Manifest.ABI == "c1" {
		p.SelectedTool = "overview"
	}
	if err != nil {
		t.Fatal(err)
	}
	l := c.Limits{MemoryMiB: 64, Calls: 4, Parallel: 2, Bytes: 1 << 20, Timeout: 3 * time.Second}
	var h *c.Host
	if os.Getenv("MODE") == "isolated" {
		h, err = c.New(t.Context(), p, l)
	} else {
		h, err = c.NewPooled(t.Context(), p, l, c.PoolOptions{MaxInstances: 4, MaxWaiting: 8, MaxUses: 10000, IdleTimeout: time.Minute, Lifetime: 30 * time.Minute})
	}
	if err != nil {
		t.Fatal(err)
	}

	return h
}
func target(ctx context.Context, call contract.Call) (json.RawMessage, error) {
	switch call.Name {
	case "customer":
		return []byte(`{"account":"B"}`), nil
	case "orders":
		return []byte("2"), nil
	case "payments":
		return []byte("7"), nil
	case "risk":
		return []byte(`"high"`), nil
	}
	return nil, fmt.Errorf("unexpected target %s", call.Name)
}

type runner interface {
	Run(context.Context, json.RawMessage, c.Target) (json.RawMessage, error)
}

func invoke(ctx context.Context, h runner) error {
	out, err := h.Run(ctx, []byte(`{"id":"A"}`), target)
	if err != nil {
		return err
	}
	if string(out) != `{"orders":2,"overdue":7,"risk":"high"}` {
		return fmt.Errorf("unexpected guest output")
	}
	return nil
}
func TestC0Idle(t *testing.T) {
	var hosts []*c.Host
	for i := 1; i <= number(t, "HOSTS", 4); i++ {
		h := guest(t)
		hosts = append(hosts, h)
		if err := invoke(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		debug.FreeOSMemory()
		usage(t, fmt.Sprintf("idleHosts=%d", i))
	}
	for _, h := range hosts {
		h.Close(context.Background())
	}
	clear(hosts)
	runtime.GC()
	debug.FreeOSMemory()
	usage(t, "closed")
}
func pressure(t *testing.T, n int) func() int64 {
	if n == 0 {
		return func() int64 { return 0 }
	}
	h := guest(t)
	t.Cleanup(func() { h.Close(context.Background()) })
	ctx, cancel := context.WithCancel(t.Context())
	var calls atomic.Int64
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if err := invoke(ctx, h); err != nil {
					if ctx.Err() == nil {
						t.Error(err)
					}
					return
				}
				calls.Add(1)
			}
		}()
	}
	time.Sleep(300 * time.Millisecond)
	if calls.Load() == 0 {
		cancel()
		wg.Wait()
		t.Fatal("no guest progress")
	}
	start := calls.Load()
	return func() int64 { cancel(); wg.Wait(); return calls.Load() - start }
}
func TestC0Pressure(t *testing.T) {
	stop := pressure(t, number(t, "WORKERS", 1))
	t.Log("pressure-ready")
	time.Sleep(time.Duration(number(t, "SECONDS_LOAD", 12)) * time.Second)
	t.Log("background calls", stop())
	usage(t, "worker")
}

// Exercise the actual shared worker limits with two independent warm publications.
func TestC0Guarded(t *testing.T) {
	w, err := c.NewWorker(c.PilotLimits())
	if err != nil {
		t.Fatal(err)
	}
	p, err := contract.Read(os.Getenv("VMCP_C0_PACKAGE"))
	if p.Manifest.ABI == "c1" {
		p.SelectedTool = "overview"
	}
	if err != nil {
		t.Fatal(err)
	}
	l := c.Limits{MemoryMiB: 64, Calls: 4, Parallel: 2, Bytes: 1 << 20, Timeout: 2 * time.Second}
	o := c.PoolOptions{MaxInstances: 1, MaxWaiting: 0, MaxUses: 10000, IdleTimeout: time.Minute, Lifetime: 30 * time.Minute}
	var pubs []*c.Publication
	for range 2 {
		pub, err := w.Open(t.Context(), p, l, &o)
		if err != nil {
			t.Fatal(err)
		}
		defer pub.Close()
		if err := invoke(t.Context(), pub); err != nil {
			t.Fatal(err)
		}
		pubs = append(pubs, pub)
	}
	if _, err = w.Open(t.Context(), p, l, &o); err != c.ErrWorkerBusy {
		t.Fatalf("third publication: %v", err)
	}
	usage(t, "warm")
	t.Log("pressure-ready")
	until := time.Now().Add(time.Duration(number(t, "SECONDS_LOAD", 12)) * time.Second)
	n := 0
	for time.Now().Before(until) {
		if err := invoke(t.Context(), pubs[n%2]); err != nil {
			t.Fatal(err)
		}
		n++
	}
	t.Log("guarded calls", n)
	usage(t, "worker")
}

func gateway(t *testing.T) ([]*upstream.Client, *performanceQueries) {
	t.Setenv("VMCP_MCP_20260728", "0")
	e := setup(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, `{"answer":42}`) }))
	t.Cleanup(api.Close)
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{{Name: "answer", Enabled: true, Method: "GET", Path: "/answer"}}}
	db := &store.Store{Pool: e.pool, Box: e.syncer.Box}
	if err := db.Do(e.ctx, func(tx *store.Tx) error {
		if _, _, err := tx.PutUpstream(e.ctx, "rest", store.UpstreamInput{Kind: "rest", REST: &cfg, Name: "REST", URL: api.URL, Transport: "streamable_http", Enabled: true}, nil, true); err != nil {
			return err
		}
		_, _, err := tx.PutVirtualServer(e.ctx, "mixed", store.VirtualServerInput{Name: "Mixed", Enabled: true, AuthRequired: true, Tools: []store.ToolSelection{{Upstream: "rest", Tool: "answer", Alias: "answer"}, {Upstream: "alpha", Tool: "add", Alias: "add"}}}, nil, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const token = "synthetic-mixed-key"
	e.exec(t, `INSERT INTO agent_keys(tenant_id,slug,key_hash,key_prefix) SELECT id,'mixed-key',$1,'synthetic' FROM tenants WHERE slug='default'`, store.HashKey(token))
	e.exec(t, `INSERT INTO agent_key_servers(agent_key_id,virtual_server_id) SELECT k.id,v.id FROM agent_keys k CROSS JOIN virtual_servers v WHERE k.slug='mixed-key' AND v.slug='mixed'`)
	snap, err := store.LoadSnapshot(e.ctx, e.pool, e.syncer.Box)
	if err != nil {
		t.Fatal(err)
	}
	snap.Audit.Mode = ""
	for _, scope := range []string{"virtual", "upstream"} {
		snap.Audit.Scopes[scope] = audit.Capture{}
	}
	q := &performanceQueries{}
	pc := e.pool.Config()
	pc.ConnConfig.Tracer = q
	pool, err := pgxpool.NewWithConfig(e.ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(e.ctx)
	recorder := audit.NewRuntime(ctx, e.pool, e.syncer.Box, log, "")
	recorder.SetSettings(snap.Audit)
	t.Cleanup(func() {
		cancel()
		<-recorder.Done()
		if s := recorder.Stats(); s.Dropped != 0 || s.Pending != 0 {
			t.Errorf("audit drain %+v", s)
		}
	})
	sessions := virtual.NewManager()
	sessions.Store = &budgetSessions{PGSessionStore: virtual.PGSessionStore{Pool: pool}}
	t.Cleanup(sessions.Close)
	mux := http.NewServeMux()
	(&virtual.Handler{Snap: budgetSnapshot{snap}, Sessions: sessions, Audit: recorder, Log: log}).Register(mux)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	var clients []*upstream.Client
	for range 8 {
		cl := upstream.NewClient(server.URL+"/mcp/v1/virtual/mixed", map[string]string{"Authorization": "Bearer " + token}, nil)
		if _, err := cl.Initialize(ctx); err != nil || cl.SessionID() == "" {
			t.Fatal("initialize", err)
		}
		t.Cleanup(func() { cl.Close(ctx) })
		for _, tc := range workload {
			if call(t, cl, tc.name, tc.args).IsError {
				t.Fatal(tc.name)
			}
		}
		clients = append(clients, cl)
	}
	return clients, q
}

var workload = []struct{ name, args string }{{"answer", "{}"}, {"add", `{"a":1,"b":2}`}}

func TestC0Mixed(t *testing.T) {
	clients, q := gateway(t)
	n := number(t, "REQUESTS", 1000)
	rate := number(t, "RATE", 200)
	if n < 100 || rate < 1 {
		t.Fatal("invalid workload")
	}
	lat := make([]time.Duration, n)
	service := make([]time.Duration, n)
	stop := pressure(t, number(t, "WORKERS", 0))
	usage(t, "start")
	before := q.queries.Load()
	start := time.Now()
	var wg sync.WaitGroup
	// Fixed scheduled arrivals include scheduler delay and client backlog.
	for j, cl := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := j; i < n; i += len(clients) {
				at := start.Add(time.Second * time.Duration(i) / time.Duration(rate))
				time.Sleep(time.Until(at))
				tc := workload[(i+i/len(clients))%2]
				now := time.Now()
				raw, err := cl.CallTool(t.Context(), tc.name, json.RawMessage(tc.args))
				end := time.Now()
				var result toolResult
				if err != nil || json.Unmarshal(raw, &result) != nil || result.IsError || len(result.Content) == 0 {
					t.Errorf("call %d %v %s", i, err, raw)
					return
				}
				lat[i] = end.Sub(at)
				service[i] = end.Sub(now)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	sql := q.queries.Load() - before
	calls := stop()
	usage(t, "end")
	for _, v := range [][]time.Duration{lat, service} {
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	}
	t.Logf("RESULT mode=%s workers=%s n=%d sql=%d guestRPS=%.0f elapsed=%.2f p50us=%d p95us=%d p99us=%d service99us=%d", os.Getenv("MODE"), os.Getenv("WORKERS"), n, sql, float64(calls)/elapsed.Seconds(), elapsed.Seconds(), lat[n/2].Microseconds(), lat[n*95/100].Microseconds(), lat[n*99/100].Microseconds(), service[n*99/100].Microseconds())
	if sql != int64(n) {
		t.Errorf("expected one foreground query per call")
	}
}

// Compare one worker cache with independent caches using identical publication
// and instance lifetimes. Limits here deliberately exceed the pilot host count.
func TestC0Sharing(t *testing.T) {
	p, err := contract.Read(os.Getenv("VMCP_C0_PACKAGE"))
	if p.Manifest.ABI == "c1" {
		p.SelectedTool = "overview"
	}
	if err != nil {
		t.Fatal(err)
	}
	n := number(t, "HOSTS", 7)
	if n < 1 || n > 32 {
		t.Fatal("expected 1..32 hosts")
	}
	cfg := c.PilotLimits()
	cfg.Hosts = n
	cfg.LinearMiB = 64 * uint32(n)
	l := c.Limits{MemoryMiB: 64, Calls: 4, Parallel: 2, Bytes: 1 << 20, Timeout: 3 * time.Second}
	o := c.PoolOptions{MaxInstances: 1, MaxUses: 20000, IdleTimeout: time.Minute, Lifetime: 30 * time.Minute}
	var w *c.Worker
	pubs := make([]*c.Publication, 0, n)
	var total time.Duration
	for i := range n {
		if i == 0 || os.Getenv("SHARE") != "1" {
			w, err = c.NewWorker(cfg)
			if err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		pub, err := w.Open(t.Context(), p, l, &o)
		if err != nil {
			t.Fatal(err)
		}
		pubs = append(pubs, pub)
		if err := invoke(t.Context(), pub); err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		total += elapsed
		debug.FreeOSMemory()
		t.Logf("OPEN count=%d us=%d totalUs=%d current=%s peak=%s", i+1, elapsed.Microseconds(), total.Microseconds(), cg("memory.current"), cg("memory.peak"))
	}
	for i := 1; i < n; i++ {
		if err := pubs[i].Close(); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	for range 10000 {
		if err := invoke(t.Context(), pubs[0]); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("REUSE nsPerCall=%d", time.Since(start).Nanoseconds()/10000)
	if err := pubs[0].Close(); err != nil {
		t.Fatal(err)
	}
	clear(pubs)
	runtime.GC()
	debug.FreeOSMemory()
	usage(t, "released")
}
