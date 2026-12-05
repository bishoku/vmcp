package controlplane_test

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"github.com/bishoku/vmcp/core/internal/workerclient"
	"github.com/bishoku/vmcp/core/internal/workerwire"
)

// A TCP relay lets us cut the connection without terminating the worker.
// TLS remains end-to-end. The child receives only its own identity and address.
type faultWorker struct {
	silent            atomic.Bool
	binary, addr, dir string
	cmd               *exec.Cmd
	listener          net.Listener
	mu                sync.Mutex
	blocked           bool
	peers             map[net.Conn]bool
	client            *workerwire.Client
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}
func startFaultWorker(t *testing.T) *faultWorker {
	t.Helper()
	dir := t.TempDir()
	binary := os.Getenv("VMCP_TEST_WORKER_BINARY")
	if binary == "" {
		binary = filepath.Join(dir, "worker")
		if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../../cmd/composite-worker").CombinedOutput(); err != nil {
			t.Fatalf("build worker: %v %s", err, out)
		}
	}
	ca := newPKI(t, "Worker CA")
	cert, key, _ := ca.leaf(t, "worker", []string{"worker.test"}, nil, false)
	_, _, gateway := ca.leaf(t, "gateway", []string{"gateway.test"}, nil, true)
	for name, data := range map[string]string{"ca": ca.caPEM, "cert": cert, "key": key} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.ca)
	port := listenLocal(t)
	f := &faultWorker{binary: binary, dir: dir, addr: port.Addr().String(), listener: listenLocal(t), peers: map[net.Conn]bool{}}
	port.Close()
	t.Cleanup(func() { f.listener.Close(); f.disconnect(); f.kill(t) })
	c, err := workerwire.NewClient(f.listener.Addr().String(), workerwire.Identity{Certificate: gateway, Roots: roots, Peer: "worker.test"})
	if err != nil {
		t.Fatal(err)
	}
	f.client = c
	go f.forward()
	f.start(t)
	return f
}
func (f *faultWorker) start(t *testing.T) {
	cmd := exec.Command(f.binary)
	cmd.Dir = f.dir
	cmd.Env = []string{"VMCP_WORKER_ADDR=" + f.addr, "VMCP_WORKER_CERT=cert", "VMCP_WORKER_KEY=key", "VMCP_WORKER_CA=ca", "VMCP_GATEWAY_DNS=gateway.test"}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.cmd = cmd
	eventuallyWorker(t, 5*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		_, err := f.client.Capacity(ctx)
		return err == nil
	})
}
func (f *faultWorker) kill(t *testing.T) {
	if f.cmd == nil {
		return
	}
	if err := f.cmd.Process.Kill(); err != nil {
		t.Error(err)
	}
	_ = f.cmd.Wait()
	f.cmd = nil
}
func (f *faultWorker) forward() {
	for {
		c, err := f.listener.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		if f.blocked {
			f.mu.Unlock()
			c.Close()
			continue
		}
		f.peers[c] = true
		f.mu.Unlock()
		go func() {
			defer func() { c.Close(); f.mu.Lock(); delete(f.peers, c); f.mu.Unlock() }()
			backend, err := net.DialTimeout("tcp", f.addr, time.Second)
			if err != nil {
				return
			}
			defer backend.Close()
			go func() { _, _ = io.Copy(backend, c); backend.Close() }()
			_, _ = io.Copy(downstream{c, &f.silent}, backend)
		}()
	}
}

// Simulate a one-way network failure without closing either TCP connection.
type downstream struct {
	dst    io.Writer
	silent *atomic.Bool
}

func (d downstream) Write(p []byte) (int, error) {
	if d.silent.Load() {
		return len(p), nil
	}
	return d.dst.Write(p)
}
func (f *faultWorker) disconnect() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blocked = true
	for c := range f.peers {
		c.Close()
	}
}
func (f *faultWorker) connect() { f.mu.Lock(); f.blocked = false; f.mu.Unlock() }

func eventuallyWorker(t *testing.T, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("worker state did not converge within", limit)
}

type interruptedREST struct {
	started, stopped     chan struct{}
	attempts, unexpected atomic.Int32
}

func (b *interruptedREST) serve(r *http.Request) bool {
	if r.URL.Path != "/customer" {
		b.unexpected.Add(1)
		return false
	}
	if r.URL.Query().Get("id") != "interrupt" {
		return false
	}
	b.attempts.Add(1)
	select {
	case b.started <- struct{}{}:
	case <-r.Context().Done():
		return true
	}
	<-r.Context().Done()
	select {
	case b.stopped <- struct{}{}:
	default:
	}
	return true
}

func TestCompositeWorkerFailures(t *testing.T) {
	exerciseWorker(t, false, &interruptedREST{started: make(chan struct{}, 4), stopped: make(chan struct{}, 4)})
}

func (b *interruptedREST) exercise(t *testing.T, a *api, f *faultWorker, s *snapshot.Syncer, m *workerclient.Manager, c *upstream.Client, url string) {
	ctx := t.Context()
	initial, err := s.AuthorizedSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	ordinary := upstream.NewClient(url+"/mcp/v1/virtual/ordinary", nil, nil)
	if _, err := ordinary.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	defer ordinary.Close(ctx)
	checkCall := func(client *upstream.Client) {
		out, err := client.CallTool(ctx, "customer", json.RawMessage(`{"id":"a"}`))
		if err != nil || !strings.Contains(string(out), `"account":"abc"`) {
			t.Fatal(string(out), err)
		}
	}
	for i, scenario := range []string{"disconnect", "silent", "crash"} {
		t.Log("interrupting REST step", scenario)
		crash := scenario == "crash"
		var old *workerwire.Remote
		for _, p := range initial.Publications.Active {
			if p.Exposed == "overview" {
				old = m.Lookup(p.Ticket)
			}
		}
		if old == nil {
			t.Fatal("missing original receipt")
		}
		// A surviving worker must recover even while the artifact table is locked.
		var unlock func()
		if !crash {
			tx, err := a.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, "LOCK TABLE plugin_artifacts IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			unlock = func() {
				if err := tx.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}
		}
		done := make(chan error, 1)
		go func() { _, err := c.CallTool(ctx, "overview", json.RawMessage(`{"id":"interrupt"}`)); done <- err }()
		select {
		case <-b.started:
		case err := <-done:
			t.Fatal("call ended before REST", err)
		case <-time.After(5 * time.Second):
			t.Fatal("REST never started")
		}
		limit := 3 * time.Second
		switch scenario {
		case "crash":
			// Kill with both an active stream and a queued invocation. No callback
			// from the queue may run on this worker or its replacement.
			queued := make(chan error, 1)
			go func() {
				_, err := old.Invoke(ctx, []byte(`{"id":"queued"}`), func(context.Context, []workerwire.Call) ([]json.RawMessage, error) {
					b.unexpected.Add(1)
					return nil, errors.New("queued step dispatched")
				})
				queued <- err
			}()
			eventuallyWorker(t, 3*time.Second, func() bool {
				sample, err := f.client.Capacity(ctx)
				return err == nil && sample.Active == 1 && sample.Waiting == 1
			})
			f.kill(t)
			select {
			case err := <-queued:
				if !errors.Is(err, workerwire.ErrUnavailable) {
					t.Fatal("queued invocation", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("queued invocation survived crash")
			}
		case "silent":
			f.silent.Store(true)
			limit = 13 * time.Second
		default:
			f.disconnect()
		}
		select {
		case <-b.stopped:
		case <-time.After(limit):
			t.Fatal("REST callback survived worker loss")
		}
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "REST steps may have completed") {
				t.Fatal("expected unavailable", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("invocation blocked")
		}
		eventuallyWorker(t, 10*time.Second, func() bool { st := workerclient.Report(s, m); return st.Ready == 0 && st.Pending == 2 })
		eventuallyWorker(t, 3*time.Second, func() bool { tools, err := c.ListTools(ctx); return err == nil && len(tools) == 0 })
		checkCall(ordinary)
		if _, err := old.Invoke(ctx, []byte("{}"), nil); !errors.Is(err, workerwire.ErrUnavailable) {
			t.Fatal("old handle still usable", err)
		}
		if crash {
			f.start(t)
		} else {
			f.silent.Store(false)
			f.connect()
		}
		eventuallyWorker(t, 30*time.Second, func() bool { return workerclient.Report(s, m).Ready == 2 })
		if unlock != nil {
			unlock()
		}
		if s.Snapshot().Revision != initial.Revision {
			t.Fatal("recovery needed a configuration change")
		}
		checkCall(c)
		if b.attempts.Load() != int32(i+1) || b.unexpected.Load() != 0 {
			t.Fatal("replayed or continued an interrupted invocation")
		}
		eventuallyWorker(t, 5*time.Second, func() bool {
			var n int
			err := a.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events step JOIN audit_events parent ON parent.operation_id=step.parent_operation_id
 WHERE step.action='composite/step' AND step.stage='outcome' AND step.status='error' AND parent.stage='outcome' AND parent.status='error' AND parent.reason LIKE '%REST steps may have completed%'`).Scan(&n)
			if err != nil {
				t.Fatal(err)
			}
			return n == i+1
		})
		g := map[string]float64{}
		workerclient.AppendTo(g, s, m)
		wantPrepare, wantRecovered := 2., float64(2*(i+1))
		if crash {
			wantPrepare, wantRecovered = 4, 4
		}
		if g["composite_prepare_total"] != wantPrepare || g["composite_leases_recovered_total"] != wantRecovered {
			t.Fatal(g)
		}
	}
	// An idle restart is detected by renewal alone. Do not send a tool call
	// until both replacement receipts are discoverable on the same revision.
	before := map[*workerwire.Remote]bool{}
	for _, p := range initial.Publications.Active {
		before[m.Lookup(p.Ticket)] = true
	}
	f.kill(t)
	f.start(t)
	eventuallyWorker(t, 30*time.Second, func() bool {
		for _, p := range initial.Publications.Active {
			if r := m.Lookup(p.Ticket); r == nil || before[r] {
				return false
			}
		}
		return s.Snapshot().Revision == initial.Revision
	})
	checkCall(c)

}
