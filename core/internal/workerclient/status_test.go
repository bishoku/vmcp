package workerclient

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/bishoku/vmcp/core/internal/testworker"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

type measured struct {
	workerwire.Backend
	reads atomic.Int64
}

func (b *measured) Capacity() workerwire.Capacity {
	b.reads.Add(1)
	return workerwire.Capacity{PublicationLimit: 2, Publications: 1, Modules: 1, MemoryMiB: 128, ReservedMiB: 64, ActiveLimit: 1, Active: 1, WaitingLimit: 8, Waiting: 2}
}

func TestScrapesUseOnlyCachedSample(t *testing.T) {
	backend := new(measured)
	s := new(snapshot.Syncer) // no pool, snapshot or database
	m := Attach(s, testworker.Start(t, backend))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); m.observe(ctx) }()
	for end := time.Now().Add(3 * time.Second); m.latest.Load() == nil; {
		if time.Now().After(end) {
			t.Fatal("missing sample")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	r := telemetry.New()
	r.SetGauges(func() map[string]float64 { g := map[string]float64{}; AppendTo(g, s, m); return g })
	scrape := func() string {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	for range 5 {
		body := scrape()
		for _, want := range []string{"vmcp_composite_worker_up 1", "vmcp_composite_modules_compiled 1", "vmcp_composite_calls_waiting 2", "vmcp_composite_invoke_busy_total 0"} {
			if !strings.Contains(body, want+"\n") {
				t.Fatal("missing", want)
			}
		}
	}
	g := map[string]float64{}
	AppendTo(g, s, m)
	if g["composite_memory_reserved_bytes"] != 64<<20 {
		t.Fatal(g)
	}
	if backend.reads.Load() != 1 {
		t.Fatal("scrape issued a worker RPC")
	}
	previous := *m.latest.Load()
	previous.at = time.Now().Add(-freshness)
	m.latest.Store(&previous)
	st := Report(s, m)
	if st.Probe != "stale" || st.Capacity != nil {
		t.Fatal(st)
	}
	body := scrape()
	if !strings.Contains(body, "vmcp_composite_worker_up 0\n") || strings.Contains(body, "vmcp_composite_calls_waiting ") {
		t.Fatal("stale capacity exported")
	}
}

func TestProbeIdentity(t *testing.T) {
	server, client := testworker.Identities(t)
	client.Peer = "unexpected.test"
	b := new(measured)
	c := testworker.Connect(t, b, server, client)
	if _, err := c.Capacity(t.Context()); workerwire.Reason(err) != "tls" || b.reads.Load() != 0 {
		t.Fatal(err)
	}
}
