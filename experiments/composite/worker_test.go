package composite

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/bishoku/vmcp/experiments/composite/contract"
)

func TestWorkerBudget(t *testing.T) {
	l := PilotLimits()
	l.Hosts = 3
	l.Waiting = 1
	w, err := NewWorker(l)
	if err != nil {
		t.Fatal(err)
	}
	p := example(t)
	o := options()
	o.MaxInstances = 1
	open := func(pool *PoolOptions) *Publication {
		h, err := w.Open(t.Context(), p, limits(), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { h.Close() })
		return h
	}
	a, b := open(nil), open(&o)
	if _, err = b.Run(t.Context(), input, mock(true)); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Open(t.Context(), p, limits(), nil); !errors.Is(err, ErrWorkerBusy) {
		t.Fatal("idle pool lost reservation", err)
	}
	entered := make(chan struct{})
	done := make(chan error, 2)
	go func() {
		_, err := a.Run(t.Context(), input, func(ctx context.Context, _ contract.Call) (json.RawMessage, error) {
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
	go func() { _, err := b.Run(t.Context(), input, mock(true)); done <- err }()
	deadline := time.Now().Add(time.Second)
	for len(w.admitted) != 2 {
		if time.Now().After(deadline) {
			t.Fatal("missing queued call")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err = b.Run(t.Context(), input, mock(true)); !errors.Is(err, ErrWorkerBusy) {
		t.Fatal(err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if w.reserved != 0 || w.hosts != 0 {
		t.Fatal("reservation leak")
	}
	if _, err = b.Run(t.Context(), input, mock(true)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestWorkerRejectsOversubscription(t *testing.T) {
	w, _ := NewWorker(PilotLimits())
	p := contract.Package{}
	l := limits()
	o := options()
	if _, err := w.Open(t.Context(), p, l, &o); err == nil {
		t.Fatal("oversized pool")
	}
	l.MemoryMiB = 129
	if _, err := w.Open(t.Context(), p, l, nil); err == nil {
		t.Fatal("oversized memory")
	}
	if _, err := w.Open(t.Context(), p, limits(), nil); err == nil || w.reserved != 0 || w.hosts != 0 {
		t.Fatal("failed compile retained capacity")
	}
}
