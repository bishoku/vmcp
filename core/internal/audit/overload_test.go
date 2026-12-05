package audit

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestRelaxPressureRecoveryAndAccounting(t *testing.T) {
	w := testWriter(nil)
	large := Event{Status: "ok", PayloadState: "redacted", Ciphertext: make([]byte, 8192), PayloadOriginalBytes: 9999, PayloadStoredBytes: 8500, PayloadRedactions: 2, PayloadExpiresAt: time.Now()}
	small := large
	small.Ciphertext = make([]byte, 64)
	// Model the outstanding group independently of the event being inspected.
	check := func(used, pending int64, input Event, omit bool) {
		t.Helper()
		w.pendingBytes.Store(used)
		w.pending.Store(pending)
		w.Record(input)
		select {
		case got := <-w.ch:
			if got.Status != input.Status || got.PayloadOriginalBytes != input.PayloadOriginalBytes || got.PayloadRedactions != input.PayloadRedactions || got.Reason != input.Reason {
				t.Fatal("metadata changed")
			}
			if omit {
				if got.PayloadState != PayloadOmittedOverload || got.Ciphertext != nil || !got.PayloadExpiresAt.IsZero() || got.PayloadStoredBytes != 0 {
					t.Fatal("inconsistent omission")
				}
			} else if got.PayloadState != input.PayloadState || len(got.Ciphertext) != len(input.Ciphertext) {
				t.Fatal("unexpected omission")
			}
			if w.pendingBytes.Load() != used+eventQueueBytes(got) {
				t.Fatal("incorrect charge")
			}
		default:
			t.Fatal("metadata lost")
		}
	}
	check(omitAtBytes-1, 1, large, true)
	check(resumeAtBytes+1, 1, large, true)
	check(resumeAtBytes+1, 1, small, false)
	check(resumeAtBytes, resumeAtEvents, large, false)
	check(0, omitAtEvents, small, true)
	check(0, resumeAtEvents+1, large, true)
	check(0, 0, large, false)
	check(omitAtBytes, 1, Event{Status: "error", Reason: "denied", PayloadState: "disabled"}, false)
	w.pendingBytes.Store(relaxQueueBytes)
	w.Record(large)
	if s := w.Stats(); s.Dropped != 1 || s.PayloadsOmitted != 4 {
		t.Fatalf("loss counters: %+v", s)
	}
}

func TestRelaxOmissionPersistsAndExports(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := t.Context()
	pool := r.Strict.Pool
	// Force pressure at enqueue. Remove the synthetic charge independently
	// of whether the background writer has already drained the event.
	r.Relax.pendingBytes.Add(omitAtBytes)
	settings := r.Settings()
	settings.Mode = "relax"
	settings.Revision++
	r.SetSettings(settings)
	e, err := r.Admit(ctx, Event{Scope: "virtual", Boundary: "virtual", Method: "tools/call", RawPayload: []byte(`{"token":"sensitive"}`)})
	if err != nil {
		t.Fatal(err)
	}
	r.Relax.pendingBytes.Add(-omitAtBytes)
	waitAudit(t, func() bool { return r.Stats().Pending == 0 })
	if s := r.Stats(); s.Dropped != 0 || s.PayloadsOmitted != 1 || s.PendingBytes != 0 {
		t.Fatalf("stats: %+v", s)
	}
	var valid bool
	err = pool.QueryRow(ctx, `SELECT a.payload_state='omitted_overload' AND a.payload_stored_bytes=0 AND a.payload_original_bytes>0 AND a.payload_redactions>0 AND p.event_id IS NULL AND a.operation_id=$2 AND a.stage='admission' AND a.status='started' FROM audit_events a LEFT JOIN audit_payloads p USING(event_id) WHERE a.event_id=$1`, e.EventID, e.OperationID).Scan(&valid)
	if err != nil || !valid {
		t.Fatal("missing omission evidence", err)
	}
	pub := &payloadPublisher{}
	exporter, err := NewPublishingExporter(pool, "overload", pub)
	if err != nil {
		t.Fatal(err)
	}
	exporter.Box = r.Box
	if err = exporter.Register(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE audit_export_state SET include_payload=true WHERE consumer='overload'"); err != nil {
		t.Fatal(err)
	}
	if _, err = exporter.Step(ctx); err != nil || len(pub.bodies) != 1 {
		t.Fatal("export", err)
	}
	var body struct {
		State   string `json:"payload_state"`
		Payload struct {
			State   string
			Content json.RawMessage
		}
	}
	if err = json.Unmarshal(pub.bodies[0], &body); err != nil || body.State != PayloadOmittedOverload || body.Payload.State != body.State || string(body.Payload.Content) != "null" {
		t.Fatal("incorrect export", err)
	}
}

func TestRelaxRetryKeepsOmissionAfterRecovery(t *testing.T) {
	attempts := 0
	w := testWriter(func(_ context.Context, b []Event) error {
		attempts++
		if len(b) != 1 || b[0].PayloadState != PayloadOmittedOverload || b[0].Ciphertext != nil {
			t.Fatal("retry changed evidence")
		}
		if attempts == 1 {
			return context.DeadlineExceeded
		}
		return nil
	})
	w.pendingBytes.Store(omitAtBytes)
	w.Record(Event{Status: "ok", PayloadState: "captured", Ciphertext: []byte("cipher")})
	w.pendingBytes.Add(-omitAtBytes)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.run(ctx)
	if attempts != 2 || w.Stats().PayloadsOmitted != 1 || w.Stats().PendingBytes != 0 {
		t.Fatal(attempts, w.Stats())
	}
}
