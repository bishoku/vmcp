package audit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/bishoku/vmcp/core/internal/secrets"
)

func TestParallelObservationLifecycle(t *testing.T) {
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var events []Event
	r := &Runtime{Box: box, Strict: &Durable{write: func(_ context.Context, e Event) error {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, e)
		return nil
	}}}
	s := DefaultSettings()
	s.Mode = "strict"
	s.Revision = 7
	s.Scopes["upstream"] = Capture{Request: true}
	r.current.Store(&s)
	const parent = "11111111-1111-4111-8111-111111111111"
	ctx := WithOperation(t.Context(), r, Event{OperationID: parent, RequestID: parent, Scope: "virtual", Method: "tools/call", Revision: 9, RawPayload: []byte("parent"), Ciphertext: []byte("parent")})
	disabled := DefaultSettings()
	disabled.Revision = 8
	disabled.Mode = "strict"
	r.SetSettings(disabled)
	fresh := WithOperation(t.Context(), r, Event{})
	if o, err := BeginObservation(fresh, "GET", func() any { t.Fatal("disabled observation prepared payload"); return nil }); o != nil || err != nil {
		t.Fatal("disabled observation wrote evidence")
	}
	var wg sync.WaitGroup
	for _, name := range []string{"east", "west"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			child, cancel := context.WithCancel(WithUpstream(ctx, name))
			defer cancel()
			o, err := BeginObservation(child, "GET", func() any { return map[string]string{"operation": name} })
			if err != nil || o == nil {
				t.Errorf("admit: %v", err)
				return
			}
			cancel()
			status := 200
			if name == "west" {
				status = 503
			}
			// Explicit provider status must survive disabled response capture.
			if err := o.Complete(child, ProtocolOutcome{HTTPStatus: status}, nil, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(events) != 4 {
		t.Fatalf("got %d writes, want exactly two per attempt", len(events))
	}
	ids := map[string]string{}
	for _, e := range events {
		if e.OperationID == parent || e.ParentOperationID != parent || e.RequestID != parent || e.PolicyRevision != 7 || e.Revision != 9 || e.Scope != "upstream" || len(e.RawPayload) != 0 {
			t.Fatal("incorrect provenance or retained raw data")
		}
		if e.Stage == "admission" {
			ids[e.Upstream] = e.OperationID
			if len(e.Ciphertext) == 0 || e.Status != "started" {
				t.Fatal("missing request evidence")
			}
		} else {
			want := map[string]string{"east": "ok", "west": "error"}[e.Upstream]
			if e.Stage != "outcome" || ids[e.Upstream] != e.OperationID || e.Status != want || e.PayloadState != "disabled" || len(e.Ciphertext) != 0 {
				t.Fatal("attempt outcome or payload crossed boundaries")
			}
		}
	}
	if ids["east"] == ids["west"] {
		t.Fatal("siblings shared an operation ID")
	}
}

func TestProtocolObservationFailureAndClassification(t *testing.T) {
	var last Event
	r := &Runtime{Strict: &Durable{write: func(ctx context.Context, e Event) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		last = e
		return nil
	}}}
	s := DefaultSettings()
	s.Mode = "strict"
	s.Scopes["system"] = Capture{Response: true}
	r.current.Store(&s)
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	r.Box = box
	ctx := WithOperation(t.Context(), r, Event{Scope: "system"})
	finish, err := Observe(ctx, "tools/call", nil)
	if err != nil || last.PayloadState != "disabled" {
		t.Fatalf("admit: %v", err)
	}
	if err := finish(json.RawMessage(`{"isError":true}`), nil); err != nil || last.Status != "tool_error" || last.Scope != "system" || len(last.Ciphertext) == 0 {
		t.Fatalf("tool outcome: %v", err)
	}
	finish, err = Observe(ctx, "tools/call", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(nil, errors.New("private transport details")); err != nil || last.Status != "error" {
		t.Fatalf("transport outcome: %v", err)
	}
	raw, err := OpenPayload(box, last.EventID, last.Ciphertext)
	if err != nil || string(raw) != `{"error":"upstream operation failed"}` {
		t.Fatal("unsafe transport evidence", err)
	}
}
