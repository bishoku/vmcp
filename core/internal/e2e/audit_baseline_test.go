//go:build auditbench

package e2e

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	"github.com/jackc/pgx/v5/pgxpool"
)

type auditProfile struct {
	Name                                                 string
	Stateless, Capture                                   bool
	Workers, ResponseFieldBytes, WriteDelayMS, TargetRPS int
}

// Count client writes, including batch flushes. A write is not necessarily
// one round trip. Inject delay only on connections used by the request path.
type measuredConn struct {
	net.Conn
	writes *atomic.Int64
	delay  time.Duration
}

func (c measuredConn) Write(b []byte) (int, error) {
	c.writes.Add(1)
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return c.Conn.Write(b)
}

func TestAuditBaseline(t *testing.T) {
	if os.Getenv("VMCP_TEST_DATABASE_URL") == "" {
		t.Fatal("use a disposable PostgreSQL cluster via scripts/benchmark-audit.sh")
	}
	seconds, err := strconv.Atoi(os.Getenv("VMCP_AUDIT_BENCH_SECONDS"))
	if err != nil || seconds < 1 || seconds > 120 {
		t.Fatal("set VMCP_AUDIT_BENCH_SECONDS to 1..120")
	}
	for _, p := range []auditProfile{
		{"session", false, false, 1, 16, 0, 0},
		{"session-capture", false, true, 1, 16, 0, 0},
		{"stateless", true, false, 1, 16, 0, 0},
		{"stateless-capture", true, true, 1, 16, 0, 0},
		{"concurrent", false, false, 64, 16, 0, 0},
		{"concurrent-capture", false, true, 64, 16, 0, 0},
		{"large", false, true, 8, 128 << 10, 0, 0},
		{"large-random", false, true, 8, 128 << 10, 0, 0},
		{"large-random-fixed", false, true, 8, 128 << 10, 0, 100},
		{"delayed", false, false, 1, 16, 2, 0},
		{"delayed-capture", false, true, 1, 16, 2, 0},
		{"fixed", false, true, 64, 16, 0, 1200},
	} {
		t.Run(p.Name, func(t *testing.T) { measureAudit(t, p, seconds) })
	}
}

func measureAudit(t *testing.T, p auditProfile, seconds int) {
	modern := "0"
	if p.Stateless {
		modern = "1"
	}
	t.Setenv("VMCP_MCP_20260728", modern)
	e := setup(t)
	var dispatches atomic.Int64
	data := strings.Repeat("x", p.ResponseFieldBytes)
	if strings.HasPrefix(p.Name, "large-random") {
		raw := make([]byte, p.ResponseFieldBytes*3/4)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		data = base64.RawStdEncoding.EncodeToString(raw)
	}
	body := []byte(`{"data":"` + data + `"}`)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		dispatches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer api.Close()
	cfg := restapi.Config{Auth: restapi.Auth{Type: "none"}, AllowInsecureHTTP: true, TimeoutSeconds: 3, Operations: []restapi.Operation{{Name: "answer", Enabled: true, Method: "GET", Path: "/"}}}
	db := &store.Store{Pool: e.pool, Box: e.syncer.Box}
	if err := db.Do(e.ctx, func(tx *store.Tx) error {
		_, _, err := tx.PutUpstream(e.ctx, "rest", store.UpstreamInput{Kind: "rest", REST: &cfg, Name: "REST", URL: api.URL, Transport: "streamable_http", Enabled: true}, nil, true)
		if err != nil {
			return err
		}
		_, _, err = tx.PutVirtualServer(e.ctx, "bench", store.VirtualServerInput{Name: "Bench", Enabled: true, AuthRequired: true, Tools: []store.ToolSelection{{Upstream: "rest", Tool: "answer", Alias: "answer"}}}, nil, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	token := func(i int) string { return fmt.Sprintf("synthetic-%d", i) }
	for i := range p.Workers {
		e.exec(t, `INSERT INTO agent_keys(tenant_id,slug,key_hash,key_prefix) SELECT id,$1,$2,'synthetic' FROM tenants WHERE slug='default'`, fmt.Sprintf("key-%d", i), store.HashKey(token(i)))
	}
	e.exec(t, `INSERT INTO agent_key_servers(agent_key_id,virtual_server_id) SELECT k.id,v.id FROM agent_keys k CROSS JOIN virtual_servers v WHERE v.slug='bench'`)
	snap, err := store.LoadSnapshot(e.ctx, e.pool, e.syncer.Box)
	if err != nil {
		t.Fatal(err)
	}
	mode := os.Getenv("VMCP_AUDIT_BENCH_MODE")
	if mode == "" {
		mode = "strict"
	}
	if mode != "strict" && mode != "relax" {
		t.Fatal("invalid benchmark mode")
	}
	snap.Audit.Mode = mode
	// The virtual response includes both text and structured content.
	snap.Audit.MaxPayloadBytes = 1 << 20
	for _, scope := range []string{"virtual", "upstream"} {
		snap.Audit.Scopes[scope] = audit.Capture{Request: p.Capture, Response: p.Capture}
	}
	optInCapture(snap)
	if err := snap.Audit.Validate(); err != nil {
		t.Fatal(err)
	}
	queries := &performanceQueries{}
	var writes atomic.Int64
	pc := e.pool.Config()
	pc.MaxConns = 64
	pc.ConnConfig.Tracer = queries
	dial := pc.ConnConfig.DialFunc
	pc.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return measuredConn{c, &writes, time.Duration(p.WriteDelayMS) * time.Millisecond}, nil
	}
	pool, err := pgxpool.NewWithConfig(e.ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(e.ctx)
	recorder := audit.NewRuntime(ctx, pool, e.syncer.Box, log, "strict")
	defer func() { cancel(); <-recorder.Done() }()
	recorder.SetSettings(snap.Audit)
	sessions := virtual.NewManager()
	tracked := &budgetSessions{PGSessionStore: virtual.PGSessionStore{Pool: pool}}
	sessions.Store = tracked
	defer sessions.Close()
	mux := http.NewServeMux()
	(&virtual.Handler{Snap: budgetSnapshot{snap}, Sessions: sessions, Audit: recorder, Log: log}).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	clients := make([]*upstream.Client, p.Workers)
	invoke := func(c *upstream.Client) bool {
		raw, err := c.CallTool(ctx, "answer", json.RawMessage("{}"))
		var result struct {
			StructuredContent struct{ Result struct{ Data string } }
		}
		return err == nil && json.Unmarshal(raw, &result) == nil && result.StructuredContent.Result.Data == data
	}
	for i := range clients {
		c := upstream.NewClient(server.URL+"/mcp/v1/virtual/bench", map[string]string{"Authorization": "Bearer " + token(i)}, nil)
		if _, err := c.Initialize(ctx); err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		if (c.SessionID() == "") != p.Stateless || !invoke(c) {
			t.Fatal("warmup or protocol negotiation failed")
		}
		clients[i] = c
	}
	drain := func() {
		deadline := time.Now().Add(15 * time.Second)
		for recorder.Stats().Pending != 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s := recorder.Stats(); s.Pending != 0 || s.Dropped != 0 || s.FailedWrites != 0 {
			t.Errorf("journal did not drain cleanly: %+v", s)
		}
	}
	drain()
	initial := recorder.Stats()
	before := auditStorage(t, e)
	stats := pool.Stat()
	q, w, l, d := queries.queries.Load(), writes.Load(), tracked.loads.Load(), dispatches.Load()
	r := runAuditLoad(clients, invoke, seconds, p.TargetRPS)
	drainStart := time.Now()
	drain()
	r.DrainMS = float64(time.Since(drainStart)) / 1e6
	r.Mode = mode
	r.AuditDropped = recorder.Stats().Dropped
	final := recorder.Stats()
	if n := final.Dequeued - initial.Dequeued; n > 0 {
		r.QueueMeanMS = float64(final.QueueWaitNanos-initial.QueueWaitNanos) / 1e6 / float64(n)
	}
	end := pool.Stat()
	r.SQL = queries.queries.Load() - q
	r.Writes = writes.Load() - w
	r.Loads = tracked.loads.Load() - l
	r.Dispatches = dispatches.Load() - d
	r.Acquires = end.AcquireCount() - stats.AcquireCount()
	r.AcquireMS = float64(end.AcquireDuration()-stats.AcquireDuration()) / float64(time.Millisecond)
	after := auditStorage(t, e)
	r.WALBytes = after.wal - before.wal
	r.TableBytes = after.tables - before.tables
	r.IndexBytes = after.indexes - before.indexes
	r.Profile = p
	r.Seconds = seconds
	r.Postgres = after.version
	r.Evidence = checkAuditEvidence(t, e, p, int64(r.Success+p.Workers))
	// Count persisted omissions independently of process counters. Include warmups
	// on both sides, just like the operation and payload integrity check.
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FILTER(WHERE payload_state='omitted_overload'), count(*) FILTER(WHERE payload_state IN ('captured','redacted')) FROM audit_events WHERE tool='answer'`).Scan(&r.PayloadsOmitted, &r.PayloadsCaptured); err != nil {
		t.Fatal(err)
	}
	r.FullCapture = r.Evidence && r.PayloadsOmitted == 0
	if r.PayloadsOmitted != final.PayloadsOmitted || (r.PayloadsOmitted > 0 && (mode != "relax" || os.Getenv("VMCP_AUDIT_ALLOW_OMISSIONS") != "1")) {
		t.Errorf("unexpected omissions: persisted=%d queued=%d", r.PayloadsOmitted, final.PayloadsOmitted)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("AUDIT_BASELINE %s", raw)
	if os.Getenv("VMCP_AUDIT_LAYOUT") == "1" {
		measureJournalLayout(t, e)
	}
	if r.Success == 0 || r.Failed+r.Dropped != 0 || r.Dispatches != int64(r.Success) || r.SQL <= 0 || r.WALBytes <= 0 || !r.Evidence {
		t.Error("invalid baseline: inspect errors, drops, dispatches and audit evidence")
	}
}

type auditMeasurement struct {
	PayloadsOmitted, PayloadsCaptured                                          int64
	FullCapture                                                                bool
	AuditDropped                                                               int64
	Mode                                                                       string
	DrainMS, QueueMeanMS                                                       float64
	Profile                                                                    auditProfile
	Postgres                                                                   string
	Seconds, Success, Failed, Dropped                                          int
	ElapsedSeconds, RPS, P50MS, P95MS, P99MS, AcquireMS                        float64
	SQL, Writes, Loads, Dispatches, Acquires, WALBytes, TableBytes, IndexBytes int64
	Evidence                                                                   bool
}

// Fixed arrivals include queue delay. Closed-loop workers issue their next
// request only after the previous response. Keep samples local to each worker.
func runAuditLoad(clients []*upstream.Client, invoke func(*upstream.Client) bool, seconds, rate int) auditMeasurement {
	var r auditMeasurement
	var wg sync.WaitGroup
	var failed atomic.Int64
	samples := make([][]time.Duration, len(clients))
	jobs := make(chan time.Time, 2*len(clients))
	start := time.Now()
	deadline := start.Add(time.Duration(seconds) * time.Second)
	for i, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				at := time.Now()
				if rate > 0 {
					var ok bool
					at, ok = <-jobs
					if !ok {
						return
					}
				} else if !at.Before(deadline) {
					return
				}
				if !invoke(c) {
					failed.Add(1)
					continue
				}
				samples[i] = append(samples[i], time.Since(at))
			}
		}()
	}
	for i := range seconds * rate {
		at := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
		time.Sleep(time.Until(at))
		select {
		case jobs <- at:
		default:
			r.Dropped++
		}
	}
	close(jobs)
	wg.Wait()
	r.ElapsedSeconds = time.Since(start).Seconds()
	all := slices.Concat(samples...)
	slices.Sort(all)
	r.Success = len(all)
	r.Failed = int(failed.Load())
	r.RPS = float64(r.Success) / r.ElapsedSeconds
	if len(all) > 0 {
		ms := func(p int) float64 { return float64(all[(len(all)*p-1)/100]) / float64(time.Millisecond) }
		r.P50MS, r.P95MS, r.P99MS = ms(50), ms(95), ms(99)
	}
	return r
}

type storageSample struct {
	wal, tables, indexes int64
	version              string
}

func auditStorage(t *testing.T, e *env) storageSample {
	t.Helper()
	var s storageSample
	var fsync bool
	err := e.pool.QueryRow(e.ctx, `SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(),'0/0')::bigint,
 (SELECT sum(pg_table_size(rel)) FROM unnest($1::regclass[]) rel),
 (SELECT sum(pg_indexes_size(rel)) FROM unnest($1::regclass[]) rel),
 current_setting('server_version'),current_setting('fsync')::boolean`, []string{"audit_events", "audit_access_domains", "audit_payloads"}).Scan(&s.wal, &s.tables, &s.indexes, &s.version, &fsync)
	if err != nil {
		t.Fatal(err)
	}
	if !fsync {
		t.Fatal("baseline requires fsync")
	}
	return s
}

// Include warmups here. Every profile owns a fresh database. Require a complete
// successful pair per operation and one linked upstream pair when capturing.
func checkAuditEvidence(t *testing.T, e *env, p auditProfile, calls int64) bool {
	t.Helper()
	var requests, bad int64
	e.exec(t, "ANALYZE audit_events, audit_payloads")
	err := e.pool.QueryRow(e.ctx, `WITH operations AS (
 SELECT e.request_id,e.operation_id,e.parent_operation_id,e.scope,
   count(*)=2 AND count(*) FILTER(WHERE stage='admission')=1
   AND count(*) FILTER(WHERE stage='outcome' AND status='ok')=1
   AND bool_and(c.event_id IS NOT NULL AND CASE WHEN $1
     THEN (e.payload_state IN ('captured','redacted') AND coalesce(octet_length(p.ciphertext)>0,false))
       OR (e.audit_mode='relax' AND e.payload_state='omitted_overload' AND e.payload_stored_bytes=0 AND p.event_id IS NULL)
     ELSE p.event_id IS NULL AND e.payload_state<>'omitted_overload' END) AS valid
 FROM audit_events e LEFT JOIN audit_access_contexts c USING(event_id,tenant_id)
 LEFT JOIN audit_payloads p USING(event_id)
 WHERE e.tool='answer'
 GROUP BY e.request_id,e.operation_id,e.parent_operation_id,e.scope
 ), requests AS (
 SELECT request_id, request_id IS NOT NULL AND bool_and(valid)
   AND count(DISTINCT coalesce(parent_operation_id,operation_id))=1
   AND count(*) FILTER(WHERE scope='virtual' AND parent_operation_id IS NULL)=1
   AND count(*) FILTER(WHERE scope='upstream' AND parent_operation_id IS NOT NULL)=CASE WHEN $1 THEN 1 ELSE 0 END
   AND count(*)=CASE WHEN $1 THEN 2 ELSE 1 END AS valid
 FROM operations GROUP BY request_id
 )
 SELECT count(*), count(*) FILTER(WHERE valid IS NOT TRUE) FROM requests`, p.Capture).Scan(&requests, &bad)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("including warmup: expected=%d requests=%d invalid=%d", calls, requests, bad)
	return requests == calls && bad == 0
}
