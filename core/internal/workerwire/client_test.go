package workerwire_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/plugins"
	"github.com/bishoku/vmcp/core/internal/testworker"
	w "github.com/bishoku/vmcp/core/internal/workerwire"
)

type fake func(context.Context, json.RawMessage, w.Batch) (json.RawMessage, error)

func (f fake) Open(context.Context, w.Spec, []byte) (w.Publication, error) { return f, nil }
func (f fake) Run(ctx context.Context, in json.RawMessage, b w.Batch) (json.RawMessage, error) {
	return f(ctx, in, b)
}
func (fake) Close() error { return nil }

var artifact = []byte("fixture")

func spec() w.Spec {
	return w.Spec{Key: w.Digest([]byte("ticket")), Digest: w.Digest(artifact), Tool: "lookup", Settings: plugins.Defaults()}
}
func echo(_ context.Context, calls []w.Call) ([]json.RawMessage, error) {
	return []json.RawMessage{calls[0].Args}, nil
}
func roundtrip(ctx context.Context, in json.RawMessage, b w.Batch) (json.RawMessage, error) {
	for range 2 {
		out, err := b(ctx, []w.Call{{Name: "customer", Args: in}})
		if err != nil {
			return nil, err
		}
		in = out[0]
	}
	return in, nil
}
func TestStreams(t *testing.T) {
	c := testworker.Start(t, fake(roundtrip))
	ctx := t.Context()
	r, err := c.Prepare(ctx, spec(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			in, _ := json.Marshal(map[string]int{"id": i})
			out, err := r.Invoke(ctx, in, echo)
			if err != nil || string(out) != string(in) {
				t.Errorf("crossed stream %d: %s %v", i, out, err)
			}
		})
	}
	wg.Wait()
	if err := r.Release(ctx); err != nil {
		t.Fatal(err)
	}
	fresh, err := c.Prepare(ctx, spec(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Invoke(ctx, []byte("{}"), echo); err == nil {
		t.Fatal("old receipt accepted")
	}
	if err := r.Release(ctx); err == nil {
		t.Fatal("old release accepted")
	}
	// A successful stream must close its request pipe before waiting on
	// response cleanup. Waiting until the caller deadline is a regression.
	short, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if _, err := fresh.Invoke(short, []byte("{}"), echo); err != nil {
		t.Fatal(err)
	}
	if short.Err() != nil {
		t.Fatal("stream cleanup waited for deadline")
	}
}
func TestPeerIdentity(t *testing.T) {
	for _, side := range []string{"gateway", "worker", "root"} {
		server, client := testworker.Identities(t)
		switch side {
		case "gateway":
			server.Peer = "other.test"
		case "worker":
			client.Peer = "other.test"
		case "root":
			_, client = testworker.Identities(t)
		}
		c := testworker.Connect(t, fake(roundtrip), server, client)
		if _, err := c.Prepare(t.Context(), spec(), artifact); err == nil {
			t.Fatal("accepted wrong", side)
		}
	}
}
func TestAbort(t *testing.T) {
	stopped := make(chan struct{})
	c := testworker.Start(t, fake(func(ctx context.Context, in json.RawMessage, b w.Batch) (json.RawMessage, error) {
		defer close(stopped)
		return roundtrip(ctx, in, b)
	}))
	r, err := c.Prepare(t.Context(), spec(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	denied := errors.New("gateway denial")
	calls := 0
	_, err = r.Invoke(t.Context(), []byte("{}"), func(context.Context, []w.Call) ([]json.RawMessage, error) { calls++; return nil, denied })
	if !errors.Is(err, denied) || calls != 1 {
		t.Fatal(err, calls)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestDeadlineCancelsStep(t *testing.T) {
	c := testworker.Start(t, fake(roundtrip))
	r, err := c.Prepare(t.Context(), spec(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Renew(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	count := 0
	_, err = r.Invoke(ctx, []byte("{}"), func(step context.Context, _ []w.Call) ([]json.RawMessage, error) {
		count++
		select {
		case <-step.Done():
			return nil, step.Err()
		case <-time.After(2 * time.Second):
			t.Fatal("step outlived deadline")
			return nil, nil
		}
	})
	if err == nil || count != 1 {
		t.Fatal(err, count)
	}
	if _, err := r.Invoke(t.Context(), []byte("{}"), echo); err != nil {
		t.Fatal(err)
	}
}

// Retiring a publication interrupts the worker's read of the next answer.
// The gateway must cancel an already-running REST callback on stream loss.
func TestRetiredDuringStep(t *testing.T) {
	started := make(chan struct{})
	c := testworker.Start(t, fake(func(ctx context.Context, in json.RawMessage, b w.Batch) (json.RawMessage, error) {
		step, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-started:
				cancel()
			case <-step.Done():
			}
		}()
		return roundtrip(step, in, b)
	}))
	s := spec()
	s.Settings.TimeoutMS = 5000
	r, err := c.Prepare(t.Context(), s, artifact)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	_, err = r.Invoke(t.Context(), []byte("{}"), func(ctx context.Context, _ []w.Call) ([]json.RawMessage, error) {
		called = true
		close(started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
			t.Fatal("worker loss did not interrupt REST")
			return nil, nil
		}
	})
	if !called || err == nil {
		t.Fatal("expected interrupted step", err)
	}
}

func TestRetirementCancelsCallbackAndFencesOldHandle(t *testing.T) {
	client := testworker.Start(t, fake(roundtrip))
	r, err := client.Prepare(t.Context(), spec(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Invoke(t.Context(), []byte("{}"), func(ctx context.Context, _ []w.Call) ([]json.RawMessage, error) {
		r.Retire()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
			t.Fatal("callback not canceled")
			return nil, nil
		}
	})
	if !errors.Is(err, w.ErrUnavailable) {
		t.Fatal(err)
	}
	fresh, err := r.Recover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Invoke(t.Context(), []byte("{}"), echo); !errors.Is(err, w.ErrUnavailable) {
		t.Fatal("retired handle revived", err)
	}
	if _, err := fresh.Invoke(t.Context(), []byte("{}"), echo); err != nil {
		t.Fatal(err)
	}
	if err := fresh.Release(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Invoke(t.Context(), []byte("{}"), echo); !errors.Is(err, w.ErrReceipt) {
		t.Fatal(err)
	}
	select {
	case <-client.Recheck():
	default:
		t.Fatal("lost receipt did not request verification")
	}
}
