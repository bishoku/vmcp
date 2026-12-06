//go:build compositecapacity

package controlplane_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/embedded"
	"github.com/bishoku/vmcp/core/internal/fixture"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/upstream"
)

// Run only through benchmark/composite/run.sh in a disposable cluster.
func TestCompositeCapacity(t *testing.T) {
	if os.Getenv("VMCP_DISPOSABLE_CAPACITY") != "1" {
		t.Fatal("requires the disposable capacity cluster")
	}
	ctx := t.Context()
	t.Setenv("VMCP_EGRESS_ALLOW_CIDRS", "10.244.0.0/16,10.96.0.0/12")
	a := setupDatabase(t, "postgres://postgres:capacity@db:5432/vmcp?sslmode=disable", os.Getenv("VMCP_MASTER_KEY"))
	files, err := os.ReadDir("/packages")
	if err != nil || len(files) == 0 || len(files) > 100 {
		t.Fatal("expected 1–100 packages", err)
	}
	if os.Getenv("CAPACITY_SMOKE") != "1" && len(files) != 100 {
		t.Fatal("full rehearsal requires 100 plugins")
	}
	useDefault := os.Getenv("CAPACITY_DEFAULT_MEMORY")
	if useDefault != "" && useDefault != "0" && useDefault != "1" {
		t.Fatal("CAPACITY_DEFAULT_MEMORY must be 0 or 1")
	}
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/customer", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(15 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"account": r.URL.Query().Get("id")})
	})
	mcp := fixture.New(fixture.Options{Token: "up-secret"})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { time.Sleep(15 * time.Millisecond); mcp.ServeHTTP(w, r) })
	ln, err := net.Listen("tcp", os.Getenv("POD_IP")+":9090")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	base := "http://" + ln.Addr().String()
	str := map[string]string{"type": "string"}
	op := map[string]any{"name": "first", "method": "GET", "path": "/customer", "enabled": true, "readOnly": true, "parameters": []any{map[string]any{"name": "id", "in": "query", "required": true, "schema": str}}, "responseSchema": map[string]any{"type": "object", "properties": map[string]any{"account": str}}}
	a.want("POST", "/api/v1/upstreams", map[string]any{"slug": "source", "name": "Source", "kind": "rest", "url": base, "rest": map[string]any{"allowInsecureHttp": true, "operations": []any{op}}}, 201)
	fx := a.upstream()
	fx["url"] = base
	a.want("POST", "/api/v1/upstreams", fx, 201)
	a.want("POST", "/api/v1/upstreams/fx/refresh-tools", map[string]any{}, 200)
	tools := []map[string]string{{"upstream": "source", "tool": "first", "alias": "direct"}, {"upstream": "fx", "tool": "echo", "alias": "echo"}}
	for i, file := range files {
		raw, err := os.ReadFile("/packages/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		v := upload(t, a, token, tenantUpload, raw, 201)
		cfg := v.Configuration
		cfg.Enabled = true
		if useDefault != "1" {
			cfg.Settings.MemoryMiB = 8
		}
		if i == 0 {
			t.Log("per-instance ceiling MiB", cfg.Settings.MemoryMiB)
		}
		if code, _, body := a.do("PUT", "/api/v1/plugins/"+v.ID, cfg, map[string]string{"If-Match": `"1"`}); code != 200 {
			t.Fatal(code, body)
		}
		slug := fmt.Sprintf("load%03d", i)
		d := store.CompositeDefinition{Slug: slug, Name: slug, PluginID: v.ID}
		for j := range 5 {
			name := fmt.Sprintf("lookup%d", j)
			d.Tools = append(d.Tools, store.CompositeTool{Name: name, Bindings: []store.CompositeBinding{{Dependency: "first", Upstream: "source", Operation: "first"}, {Dependency: "second", Upstream: "source", Operation: "first"}}})
			tools = append(tools, map[string]string{"upstream": slug, "tool": name, "alias": slug + "_" + name})
		}
		a.want("POST", composites, d, 201)
		a.want("PATCH", "/api/v1/upstreams/"+slug, map[string]any{"enabled": true}, 200)
		if i%10 == 0 {
			t.Log("loaded", i+1)
		}
	}
	a.want("POST", "/api/v1/virtual-servers", map[string]any{"slug": "capacity", "name": "Capacity", "authRequired": false, "tools": tools}, 201)
	delay, err := strconv.Atoi(os.Getenv("CAPACITY_DB_DELAY_MS"))
	if err != nil || delay < 0 || delay > 100 {
		t.Fatal("invalid DB delay")
	}
	if delay > 0 {
		capacityProxy(t, time.Duration(delay)*time.Millisecond)
	}
	t.Log("fixture ready", delay, "ms per outbound DB chunk")
	start := time.Now()
	nodes := []string{"http://left:8080", "http://right:8080"}
	var clients []*upstream.Client
	for _, node := range nodes {
		var status struct {
			Composite embedded.Status `json:"composite"`
		}
		httpClient := http.Client{Timeout: 3 * time.Second}
		for {
			resp, err := httpClient.Get(node + "/readyz")
			if err == nil {
				status.Composite = embedded.Status{}
				err = json.NewDecoder(resp.Body).Decode(&status)
				resp.Body.Close()
				if err == nil && status.Composite.Ready == len(tools)-2 {
					break
				}
			}
			if time.Since(start) > 8*time.Minute {
				t.Fatal(node, status, err)
			}
			time.Sleep(time.Second)
		}
		t.Log(node, "ready after", time.Since(start), status)
		client := upstream.NewClient(node+"/mcp/v1/virtual/capacity", nil, nil)
		if _, err := client.Initialize(ctx); err != nil {
			t.Fatal(err)
		}
		if client.SessionID() != "" {
			t.Fatal("expected stateless MCP")
		}
		defer client.Close(ctx)
		clients = append(clients, client)
	}
	if _, err := a.pool.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, "SELECT pg_stat_statements_reset()"); err != nil {
		t.Fatal(err)
	}
	var total, steps int
	var lsn string
	if err := a.pool.QueryRow(ctx, "select pg_current_wal_insert_lsn()::text").Scan(&lsn); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []struct {
		name          string
		rate, seconds int
	}{{"direct", 250, 10}, {"echo", 250, 10}, {"uniform", 250, 60}, {"skew", 250, 20}, {"burst", 500, 10}, {"recovery", 250, 10}} {
		if os.Getenv("CAPACITY_SMOKE") == "1" {
			phase.rate = 10
			phase.seconds = 1
		}
		n := phase.rate * phase.seconds
		latencies := make([]time.Duration, n)
		before := hits.Load()
		var failed atomic.Int64
		var wg sync.WaitGroup
		slots := make(chan struct{}, 256)
		start := time.Now()
		for i := range n {
			due := start.Add(time.Duration(i) * time.Second / time.Duration(phase.rate))
			time.Sleep(time.Until(due))
			select {
			case slots <- struct{}{}:
			default:
				wg.Wait()
				t.Fatal("load generator saturated", phase.name, i)
			}
			wg.Go(func() {
				defer func() { <-slots }()
				id := strconv.Itoa(total+i) + "-end"
				field, want, tool := "id", id, phase.name
				switch phase.name {
				case "echo":
					field = "message"
				case "direct":
				default:
					index := i % (len(tools) - 2)
					if phase.name == "skew" && i%10 < 8 {
						index = 0
					} else if phase.name == "skew" {
						index = 1 + (i/10*2+i%2)%(len(tools)-3)
					}
					choice := tools[2+index]
					tool = choice["alias"]
					want = choice["upstream"] + "/" + id
				}
				args, _ := json.Marshal(map[string]string{field: id})
				call, cancel := context.WithTimeout(ctx, 6*time.Second)
				defer cancel()
				out, err := clients[(i+i/(len(tools)-2))%2].CallTool(call, tool, args)
				latencies[i] = time.Since(due)
				if err != nil || !strings.Contains(string(out), `"`+want+`"`) {
					if failed.Add(1) <= 2 {
						t.Logf("%s: %v %.180s", tool, err, out)
					}
				}
			})
		}
		wg.Wait()
		total += n
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		t.Logf("%s scheduled=%d failed=%d provider=%d elapsed=%s p50=%s p95=%s p99=%s", phase.name, n, failed.Load(), hits.Load()-before, time.Since(start), latencies[(n-1)/2], latencies[(n*95-1)/100], latencies[(n*99-1)/100])
		if phase.name != "direct" && phase.name != "echo" {
			steps += 2 * n
		}
		if phase.name == "uniform" || phase.name == "skew" || phase.name == "recovery" {
			if latencies[(n*95-1)/100] >= 100*time.Millisecond || latencies[(n*99-1)/100] >= 250*time.Millisecond {
				t.Error("steady latency target missed", phase.name)
			}
		}
		expected := int64(2 * n)
		if phase.name == "echo" {
			expected = 0
		}
		if phase.name == "direct" {
			expected = int64(n)
		}
		if failed.Load() != 0 || hits.Load()-before != expected {
			t.Error("incorrect completion or provider count", phase.name)
		}
		var calls int64
		if err := a.pool.QueryRow(ctx, "SELECT coalesce(sum(calls),0)::bigint FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database())").Scan(&calls); err != nil {
			t.Fatal(err)
		}
		t.Log("cumulative database statements", calls)
		for _, node := range nodes {
			capacityMetrics(t, node)
		}
	}
	var roots, children, bad int
	for deadline := time.Now().Add(30 * time.Second); ; {
		err := a.pool.QueryRow(ctx, `WITH pairs AS (
    SELECT operation_id, method, parent_operation_id, count(*) n,
           count(*) FILTER (WHERE stage='admission' AND status='started') started,
           count(*) FILTER (WHERE stage='outcome' AND status='ok') finished
    FROM audit_events WHERE virtual_server='capacity' GROUP BY 1,2,3
), tree AS (
    SELECT r.operation_id, count(c.operation_id) kids
    FROM pairs r LEFT JOIN pairs c ON c.parent_operation_id=r.operation_id
    WHERE r.method='tools/call' AND r.parent_operation_id IS NULL GROUP BY 1
)
SELECT (SELECT count(*) FROM tree),
       count(*) FILTER (WHERE method='composite/step'),
       count(*) FILTER (WHERE n<>2 OR started<>1 OR finished<>1 OR p.operation_id IS NULL
          OR method NOT IN ('tools/call','composite/step')
          OR (method='tools/call' AND parent_operation_id IS NOT NULL)
          OR (method='composite/step' AND parent.operation_id IS NULL))
       + (SELECT count(*) FROM tree WHERE kids NOT IN (0,2))
FROM pairs p LEFT JOIN tree parent ON parent.operation_id=p.parent_operation_id`).Scan(&roots, &children, &bad)
		if err != nil {
			t.Fatal(err)
		}
		if roots == total && children == steps && bad == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("audit roots=%d/%d steps=%d/%d invalid=%d", roots, total, children, steps, bad)
			break
		}
		time.Sleep(time.Second)
	}
	var wal int64
	if err := a.pool.QueryRow(ctx, "select pg_wal_lsn_diff(pg_current_wal_insert_lsn(),$1::pg_lsn)::bigint", lsn).Scan(&wal); err != nil {
		t.Fatal(err)
	}
	t.Log("audit roots", roots, "steps", children, "invalid", bad, "WAL bytes", wal)
}

func capacityMetrics(t *testing.T, node string) {
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(node + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sums := map[string]float64{}
	scan := bufio.NewScanner(resp.Body)
	for scan.Scan() {
		f := strings.Fields(scan.Text())
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		name, _, _ := strings.Cut(f[0], "{")
		switch name {
		case "vmcp_wasm_checkout_seconds_count", "vmcp_wasm_checkout_seconds_sum", "vmcp_wasm_reserved_bytes", "vmcp_wasm_plugin_linear_bytes", "vmcp_wasm_plugin_idle", "vmcp_audit_dropped_total", "vmcp_pool_acquire_seconds_total", "vmcp_pool_empty_acquires_total", "vmcp_audit_payloads_omitted_total":
		case "vmcp_wasm_plugin_events_total":
			if !strings.Contains(f[0], `event="rejected"`) {
				continue
			}
			name = "rejected"
		default:
			continue
		}
		v, err := strconv.ParseFloat(f[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		sums[name] += v
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	t.Log(node, sums)
	for _, k := range []string{"rejected", "vmcp_audit_dropped_total", "vmcp_wasm_reserved_bytes"} {
		if _, ok := sums[k]; !ok {
			t.Error("missing metric", k)
		}
	}
	if sums["rejected"] != 0 {
		t.Error("pool rejections")
	}
	if sums["vmcp_audit_dropped_total"] != 0 {
		t.Error("audit loss")
	}
}

// Delay only the gateway-to-Postgres direction. TCP can split or coalesce
// writes, so this is a sensitivity experiment, not an exact RTT emulator.
func capacityProxy(t *testing.T, delay time.Duration) {
	ln, err := net.Listen("tcp", os.Getenv("POD_IP")+":5432")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				db, err := net.DialTimeout("tcp", "db:5432", 3*time.Second)
				if err != nil {
					return
				}
				defer db.Close()
				go func() { _, _ = io.Copy(client, db); client.Close() }()
				buf := make([]byte, 64<<10)
				for {
					n, err := client.Read(buf)
					if n > 0 {
						time.Sleep(delay)
						if _, werr := db.Write(buf[:n]); werr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}(client)
		}
	}()
}
