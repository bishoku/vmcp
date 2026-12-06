package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/testdb"
)

type pausedSink struct {
	bodies    [][]byte
	beforeAck func()
}

func (s *pausedSink) Publish(_ context.Context, _ string, body []byte) error {
	s.bodies = append(s.bodies, bytes.Clone(body))
	if s.beforeAck != nil {
		s.beforeAck()
		return errors.New("lost acknowledgement")
	}
	return nil
}
func (*pausedSink) Close() {}

func TestAuditRotationDuringDelivery(t *testing.T) { exerciseAuditRecovery(t, nil) }

// Pause at the network boundary after the encrypted snapshot commits. The
// maintenance operations below run while the delivery lease is outstanding.
func exerciseAuditRecovery(t *testing.T, restore func(*testing.T, string) string) {
	t.Helper()
	ctx := t.Context()
	url := testdb.New(t)
	if err := store.Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	oldKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	old, err := secrets.NewKeyring("old", map[string]string{"old": oldKey}, false)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := secrets.NewKeyring("new", map[string]string{"new": newKey}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VMCP_DATABASE_URL", url)
	t.Setenv("VMCP_MASTER_KEY", newKey)
	t.Setenv("VMCP_KEY_ID", "new")
	t.Setenv("VMCP_DECRYPT_KEYS", `{"old":"`+oldKey+`"}`)
	t.Setenv("VMCP_CIPHERTEXT_WRITE_VERSION", "v1")
	t.Setenv("VMCP_ALLOW_LEGACY_CIPHERTEXT", "false")
	const id = "11111111-1111-4111-8111-111111111111"
	const body = `{"value":"retained"}`
	cipher, err := old.SealBound([]byte(body), id, "audit.payload")
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO audit_events(event_id,ts,virtual_server,method,status,payload_state,policy_revision)
 VALUES($1,now()-interval '3 days','','fixture','ok','captured',9007199254740993)`, id)
	exec("INSERT INTO audit_payloads(event_id,ciphertext,expires_at) VALUES($1,$2,now()-interval '1 day')", id, cipher)
	sink := &pausedSink{}
	worker, err := audit.NewPublishingExporter(pool, "recovery", sink)
	if err != nil {
		t.Fatal(err)
	}
	worker.Box = old
	if err = worker.Register(ctx); err != nil {
		t.Fatal(err)
	}
	exec("UPDATE audit_export_state SET include_payload=true")
	purge := func(payload, metadata int64) {
		t.Helper()
		if n, err := audit.PurgePayloads(ctx, pool); err != nil || n != payload {
			t.Fatalf("payload purge %d want %d: %v", n, payload, err)
		}
		if n, err := audit.Purge(ctx, pool, 24*time.Hour); err != nil || n != metadata {
			t.Fatalf("metadata purge %d want %d: %v", n, metadata, err)
		}
	}
	purge(0, 0) // active consumer has no snapshot yet
	sink.beforeAck = func() {
		exec("INSERT INTO audit_legal_holds(event_id,reason) VALUES($1,'case')", id)
		exec("INSERT INTO audit_events(virtual_server,method,status) VALUES('','during-delivery','ok')")
		if err := run(); err != nil {
			t.Fatal(err)
		}
		purge(0, 0)
	}
	if worked, err := worker.Step(ctx); err != nil || !worked || len(sink.bodies) != 1 {
		t.Fatal(worked, err)
	}
	sink.beforeAck = nil
	if restore != nil {
		recovered := restore(t, url)
		pool, err = store.Connect(ctx, recovered)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		if err = store.CheckSchema(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	var rotated []byte
	if err = pool.QueryRow(ctx, "SELECT ciphertext FROM audit_payloads WHERE event_id=$1", id).Scan(&rotated); err != nil {
		t.Fatal(err)
	}
	if plain, err := audit.OpenPayload(fresh, id, rotated); err != nil || string(plain) != body {
		t.Fatal("rotated payload", err)
	}
	purge(0, 0)
	exec("DELETE FROM audit_legal_holds WHERE event_id=$1", id)
	purge(1, 0) // frozen delivery survives independent payload expiry
	worker, err = audit.NewPublishingExporter(pool, "recovery", sink)
	if err != nil {
		t.Fatal(err)
	}
	worker.Box = fresh
	exec("UPDATE audit_export_state SET include_payload=false")
	exec("UPDATE audit_deliveries SET next_attempt=now()")
	if worked, err := worker.Step(ctx); !worked || err == nil || len(sink.bodies) != 1 {
		t.Fatal("revoked snapshot sent", worked, err)
	}
	exec("UPDATE audit_export_state SET include_payload=true")
	exec("UPDATE audit_deliveries SET next_attempt=now()")
	if worked, err := worker.Step(ctx); !worked || err != nil || len(sink.bodies) != 2 || !bytes.Equal(sink.bodies[0], sink.bodies[1]) {
		t.Fatal("retry changed", worked, err)
	}
	var msg struct {
		Revision int64 `json:"policy_revision"`
		Payload  struct {
			State   string
			Content struct{ Value string }
		}
	}
	if err = json.Unmarshal(sink.bodies[1], &msg); err != nil || msg.Revision != 9007199254740993 || msg.Payload.State != "captured" || msg.Payload.Content.Value != "retained" {
		t.Fatal("incorrect snapshot", err)
	}
	var delivered bool
	if err = pool.QueryRow(ctx, "SELECT state='delivered' AND envelope IS NULL FROM audit_deliveries WHERE event_id=$1", id).Scan(&delivered); err != nil || !delivered {
		t.Fatal("receipt", err)
	}
	purge(0, 1)
	if worked, err := worker.Step(ctx); !worked || err != nil || len(sink.bodies) != 3 || !bytes.Contains(sink.bodies[2], []byte("during-delivery")) {
		t.Fatal("late event missing", worked, err)
	}
}
