package audit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/secrets"
)

func payloadRuntime(t *testing.T) (*Runtime, context.CancelFunc) {
	t.Helper()
	pool := batchDatabase(t)
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := NewRuntime(ctx, pool, box, slog.New(slog.NewTextHandler(io.Discard, nil)), "strict")
	t.Cleanup(func() { cancel(); <-r.Done() })
	s := DefaultSettings()
	s.Mode = "strict"
	s.Revision = 9
	s.Scopes["virtual"] = Capture{true, true}
	s.Rules = []Rule{{"email", `[A-Za-z]+@example\.com`}}
	r.SetSettings(s)
	return r, cancel
}
func TestPayloadAtomicPersistenceAndPinnedMode(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := context.Background()
	event, err := r.Admit(ctx, Event{Scope: "virtual", Boundary: "virtual", RawPayload: []byte(`{"email":"a@example.com","token":"never-store"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var cipher []byte
	if err = r.Strict.Pool.QueryRow(ctx, `SELECT p.ciphertext FROM audit_payloads p JOIN audit_events a USING(event_id) WHERE a.event_id=$1`, event.EventID).Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	raw, err := r.Box.OpenBound(cipher, event.EventID, "audit.payload")
	if err != nil || string(raw) != `{"email":"[REDACTED]","token":"[REDACTED]"}` {
		t.Fatal(string(raw), err)
	}
	// Changing settings cannot change the outcome guarantee or masking policy.
	s := DefaultSettings()
	s.Mode = "relax"
	s.Revision = 10
	r.SetSettings(s)
	if current := r.Settings(); current.Mode != "relax" || current.Revision != 10 {
		t.Fatal("new policy not applied", current)
	}
	event.Status = "ok"
	event.RawPayload = []byte(`{"email":"b@example.com"}`)
	if err = r.Complete(ctx, event); err != nil {
		t.Fatal(err)
	}
	var mode, state string
	var rev int
	if err = r.Strict.Pool.QueryRow(ctx, `SELECT audit_mode,payload_state,policy_revision FROM audit_events WHERE operation_id=$1 AND stage='outcome'`, event.OperationID).Scan(&mode, &state, &rev); err != nil || mode != "strict" || state != "redacted" || rev != 9 {
		t.Fatal(mode, state, rev, err)
	}
	// Encryption is bound to the event: copied ciphertext must not decrypt elsewhere.
	if _, err = r.Box.OpenBound(cipher, OutcomeID(event.OperationID), "audit.payload"); err == nil {
		t.Fatal("ciphertext context not enforced")
	}
	next, err := r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"email":"c@example.com"}`)})
	if err != nil || next.Mode != "relax" || next.PolicyRevision != 10 || next.PayloadState != "disabled" {
		t.Fatal("new operation did not use updated policy", next, err)
	}
}
func TestPayloadFailureRollsBackMetadataAndRelaxDoesNotBlock(t *testing.T) {
	r, cancel := payloadRuntime(t)
	ctx := context.Background()
	_, err := r.Strict.Pool.Exec(ctx, `CREATE FUNCTION reject_payload() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected payload write failure' USING ERRCODE='53100'; END $$; CREATE TRIGGER reject_payload BEFORE INSERT ON audit_payloads FOR EACH ROW EXECUTE FUNCTION reject_payload()`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"x":1}`)}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("strict accepted failure", err)
	}
	var n int
	_ = r.Strict.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n)
	if n != 0 {
		t.Fatal("orphan metadata committed")
	}
	s := r.Settings()
	s.Mode = "relax"
	r.SetSettings(s)
	event, err := r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"x":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	event.Status = "ok"
	event.RawPayload = json.RawMessage(`{"ok":true}`)
	if err = r.Complete(ctx, event); err != nil {
		t.Fatal(err)
	}
	// Let the existing writer retry path stop promptly at shutdown in this test.
	r.Relax.shutdownTimeout = 50 * time.Millisecond
	cancel()
	<-r.Done()
	if r.Stats().Dropped == 0 {
		t.Fatal("lost relaxed events not counted")
	}
	_ = r.Strict.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n)
	if n != 0 {
		t.Fatal("relax committed partial pair")
	}
}
func TestPayloadIndependentExpiry(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := context.Background()
	e, err := r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"x":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Strict.Pool.Exec(ctx, `UPDATE audit_payloads SET expires_at=now()-interval '1 second'`)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := PurgePayloads(ctx, r.Strict.Pool); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var n int
	_ = r.Strict.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE event_id=$1`, e.EventID).Scan(&n)
	if n != 1 {
		t.Fatal("metadata expired with payload")
	}
}

func TestMetadataPurgeWaitsForPayloadCleanup(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := context.Background()
	// A standalone event avoids altering immutable metadata to simulate age.
	if err := r.Write(ctx, Event{Time: time.Now().Add(-48 * time.Hour), Status: "ok", Scope: "virtual", Direction: "response", RawPayload: []byte(`{"x":1}`)}); err != nil {
		t.Fatal(err)
	}
	if n, err := Purge(ctx, r.Strict.Pool, 24*time.Hour); err != nil || n != 0 {
		t.Fatal("metadata purge bypassed payload retention", n, err)
	}
	var count int
	if err := r.Strict.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_payloads WHERE expires_at>now()`).Scan(&count); err != nil || count != 1 {
		t.Fatal("unexpired payload lost", count, err)
	}
	if _, err := r.Strict.Pool.Exec(ctx, `UPDATE audit_payloads SET expires_at=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	// Metadata deletion must defer to the payload purger even after expiry.
	if n, err := Purge(ctx, r.Strict.Pool, 24*time.Hour); err != nil || n != 0 {
		t.Fatal("metadata bypassed payload cleanup", n, err)
	}
	if n, err := PurgePayloads(ctx, r.Strict.Pool); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := Purge(ctx, r.Strict.Pool, 24*time.Hour); err != nil || n != 1 {
		t.Fatal("metadata not released after payload cleanup", n, err)
	}
}

type payloadPublisher struct {
	bodies [][]byte
	fail   bool
}

func (p *payloadPublisher) Publish(_ context.Context, _ string, body []byte) error {
	p.bodies = append(p.bodies, append([]byte(nil), body...))
	if p.fail {
		return errors.New("temporary failure")
	}
	return nil
}
func (*payloadPublisher) Close() {}
func TestPayloadExportStableAcrossRetryAndExpiry(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := context.Background()
	e, err := r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"padding":"` + string(bytes.Repeat([]byte("x"), 8192)) + `","email":"a@example.com","token":"never-export","content":[{"type":"text","text":"{\"token\":\"never-export\"}"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	publisher := &payloadPublisher{fail: true}
	exporter, err := NewPublishingExporter(r.Strict.Pool, "payload-test", publisher)
	if err != nil {
		t.Fatal(err)
	}
	exporter.Box = r.Box
	if err = exporter.Register(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = r.Strict.Pool.Exec(ctx, `UPDATE audit_export_state SET include_payload=true WHERE consumer='payload-test'`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exporter.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if len(publisher.bodies) != 1 {
		t.Fatal("no export")
	}
	if !json.Valid(publisher.bodies[0]) {
		t.Fatal("invalid export")
	}
	var envelope map[string]any
	_ = json.Unmarshal(publisher.bodies[0], &envelope)
	if envelope["payload"] == nil {
		t.Fatal("payload missing")
	}
	if bytes.Contains(publisher.bodies[0], []byte("never-export")) || bytes.Contains(publisher.bodies[0], []byte("a@example.com")) {
		t.Fatal("export contains an unmasked secret")
	}
	_, err = r.Strict.Pool.Exec(ctx, `DELETE FROM audit_payloads WHERE event_id=$1`, e.EventID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Strict.Pool.Exec(ctx, `UPDATE audit_deliveries SET next_attempt=now() WHERE consumer='payload-test'`)
	if err != nil {
		t.Fatal(err)
	}
	publisher.fail = false
	if _, err = exporter.Step(ctx); err != nil {
		t.Fatal(err)
	}
	if len(publisher.bodies) != 2 || string(publisher.bodies[0]) != string(publisher.bodies[1]) {
		t.Fatal("retry envelope changed")
	}
	var saved []byte
	if err = r.Strict.Pool.QueryRow(ctx, `SELECT envelope FROM audit_deliveries WHERE consumer='payload-test' AND event_id=$1`, e.EventID).Scan(&saved); err != nil || len(saved) != 0 {
		t.Fatal("delivered payload snapshot retained", err)
	}
}

func TestDeploymentModeAndPolicyOverride(t *testing.T) {
	for raw, want := range map[string]string{"": "relax", "best_effort": "relax", "relax": "relax", "strict": "strict"} {
		mode, err := DeploymentMode(raw)
		if err != nil || mode != want {
			t.Fatal(raw, mode, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		r := NewRuntime(ctx, nil, nil, slog.Default(), raw)
		pinned := r.Pin(Event{})
		if pinned.Mode != want || r.Stats().Mode != want {
			t.Fatal(raw)
		}
		s := DefaultSettings()
		s.Mode = "strict"
		if want == "strict" {
			s.Mode = "relax"
		}
		r.SetSettings(s)
		if r.Pin(Event{}).Mode != s.Mode || r.Pin(pinned).Mode != want {
			t.Fatal("mode changed in flight")
		}
		cancel()
		<-r.Done()
	}
	if _, err := DeploymentMode("strcit"); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

func TestPayloadCodecCompatibilityAndBounds(t *testing.T) {
	box, err := secrets.NewBox(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	seal := func(raw []byte) []byte {
		c, err := box.SealBound(raw, "event", "audit.payload")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	raw := append(append([]byte{'"'}, bytes.Repeat([]byte("a"), maxCaptureBytes-2)...), '"')
	packed := packPayload(raw)
	if len(packed) >= len(raw) {
		t.Fatal("expected smaller frame")
	}
	for _, v := range [][]byte{raw, packed} {
		c := seal(v)
		out, err := OpenPayload(box, "event", c)
		if err != nil || !bytes.Equal(raw, out) {
			t.Fatal("round trip failed", err)
		}
		if _, err := OpenPayload(box, "other", c); err == nil {
			t.Fatal("wrong event accepted")
		}
		c[len(c)-1] ^= 1
		if _, err := OpenPayload(box, "event", c); err == nil {
			t.Fatal("corruption accepted")
		}
	}
	for _, v := range [][]byte{packed[:len(packed)-1], []byte("\x00unknown"), packPayload(append(raw, ' '))} {
		if _, err := OpenPayload(box, "event", seal(v)); err == nil {
			t.Fatal("invalid frame accepted")
		}
	}
}

func TestCompressedCapturePreservesMaskedEvidence(t *testing.T) {
	r, _ := payloadRuntime(t)
	body := append([]byte(`{"token":"never-store","data":"`), bytes.Repeat([]byte("v"), 16384)...)
	body = append(body, '"', '}')
	e, err := r.Admit(t.Context(), Event{Scope: "virtual", RawPayload: body})
	if err != nil {
		t.Fatal(err)
	}
	var ciphertext []byte
	var size int
	if err = r.Strict.Pool.QueryRow(t.Context(), `SELECT ciphertext,payload_stored_bytes FROM audit_payloads JOIN audit_events USING(event_id) WHERE event_id=$1`, e.EventID).Scan(&ciphertext, &size); err != nil {
		t.Fatal(err)
	}
	raw, err := OpenPayload(r.Box, e.EventID, ciphertext)
	if err != nil || len(raw) != size || len(ciphertext) >= size || bytes.Contains(raw, []byte("never-store")) || !bytes.Contains(raw, []byte("[REDACTED]")) {
		t.Fatal("compressed evidence mismatch", err)
	}
}

func TestExportTenantBoundaryAndRevocationBeforeFreeze(t *testing.T) {
	r, _ := payloadRuntime(t)
	ctx := t.Context()
	pool := r.Strict.Pool
	pub := &payloadPublisher{}
	exporter, err := NewPublishingExporter(pool, "boundary", pub)
	if err != nil {
		t.Fatal(err)
	}
	exporter.Box = r.Box
	if err = exporter.Register(ctx); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE audit_export_state SET include_payload=true")
	exec("INSERT INTO audit_events(tenant_id,virtual_server,method,status) VALUES('foreign','','private','ok')")
	if worked, err := exporter.Step(ctx); err != nil || worked {
		t.Fatal("foreign discovery", worked, err)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_deliveries").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	// A receipt queued before the tenant check must not be claimable either.
	exec("INSERT INTO audit_deliveries(consumer,event_id) SELECT 'boundary',event_id FROM audit_events")
	e, err := r.Admit(ctx, Event{Scope: "virtual", RawPayload: []byte(`{"value":"local"}`)})
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE audit_payloads SET tenant_id='foreign' WHERE event_id=$1", e.EventID)
	if worked, err := exporter.Step(ctx); !worked || err == nil || len(pub.bodies) != 0 {
		t.Fatal("mismatched payload", worked, err)
	}
	exec("UPDATE audit_payloads SET tenant_id=vmcp_tenant_id() WHERE event_id=$1", e.EventID)
	exec("UPDATE audit_deliveries SET next_attempt=now()")
	lease, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	claim, err := exporter.claimOne(ctx, lease)
	if err != nil || claim.id != e.EventID {
		t.Fatal("claim", err)
	}
	exec("UPDATE audit_export_state SET include_payload=false")
	if _, err = exporter.freeze(ctx, claim, lease); err == nil {
		t.Fatal("froze payload after revocation")
	}
	exec("UPDATE audit_deliveries SET lease_until=now()-interval '1 minute'")
	if worked, err := exporter.Step(ctx); err != nil || !worked || len(pub.bodies) != 1 {
		t.Fatal(worked, err)
	}
	var metadata map[string]json.RawMessage
	if err = json.Unmarshal(pub.bodies[0], &metadata); err != nil || metadata["payload"] != nil || string(metadata["tenant_id"]) != "\"default\"" {
		t.Fatal("unexpected delivery", err)
	}
	if worked, err := exporter.Step(ctx); err != nil || worked {
		t.Fatal("foreign receipt claimed", worked, err)
	}
}
