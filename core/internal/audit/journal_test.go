package audit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestJournalCommitBoundary(t *testing.T) {
	pool := batchDatabase(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SET LOCAL synchronous_commit=off"); err != nil {
		t.Fatal(err)
	}
	e := batchEvents(t, 1)[0].event
	if err = Insert(ctx, tx, e); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err = tx.QueryRow(ctx, "SHOW synchronous_commit").Scan(&mode); err != nil || mode != "on" {
		t.Fatal("append did not force synchronous commit", mode, err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// An implicit transaction can fail after the statement has produced rows.
	// The caller must observe the commit error and no evidence may survive.
	if _, err = pool.Exec(ctx, `CREATE FUNCTION reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'commit failure' USING ERRCODE='23514'; END $$;
 CREATE CONSTRAINT TRIGGER reject_commit AFTER INSERT ON audit_events
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_commit()`); err != nil {
		t.Fatal(err)
	}
	var pg *pgconn.PgError
	if err = Persist(ctx, pool, e); !errors.As(err, &pg) || pg.Code != "23514" {
		t.Fatalf("missing deferred failure: %v", err)
	}
	var n int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM audit_events").Scan(&n); err != nil || n != 0 {
		t.Fatal("rollback leaked evidence", n, err)
	}
}

func TestJournalReplayAfterExpiry(t *testing.T) {
	pool := batchDatabase(t)
	ctx := t.Context()
	batch := batchEvents(t, 2)
	e := &batch[0].event
	e.Access = tenantAccess()
	e.Ciphertext = []byte("encrypted fixture")
	e.PayloadExpiresAt = time.Now().Add(-time.Hour)
	if err := Persist(ctx, pool, *e); err != nil {
		t.Fatal(err)
	}
	if n, err := PurgePayloads(ctx, pool); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := Persist(ctx, pool, *e); err != nil {
		t.Fatal(err)
	}
	e.Ciphertext = []byte("replacement")
	if err := persistBatch(ctx, pool, batch); err == nil {
		t.Fatal("conflicting replay accepted")
	}
	var events, payloads int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM audit_events),(SELECT count(*) FROM audit_payloads)").Scan(&events, &payloads); err != nil || events != 1 || payloads != 0 {
		t.Fatal("conflict committed peer or resurrected content", events, payloads, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE audit_events SET status='denied'"); err == nil {
		t.Fatal("journal rewrite accepted")
	}
}

func TestConcurrentJournalReplay(t *testing.T) {
	pool := batchDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	e := batchEvents(t, 1)[0].event
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if err = Insert(ctx, tx, e); err != nil {
		t.Fatal(err)
	}
	same, conflict := make(chan error, 1), make(chan error, 1)
	go func() { same <- Persist(ctx, pool, e) }()
	other := e
	other.Status = "denied"
	go func() { conflict <- Persist(ctx, pool, other) }()
	// Both candidates must have reached the unique index before the first
	// transaction commits. This exercises the post-conflict snapshot.
	for {
		var waiting int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted AND transactionid=pg_current_xact_id()::text::xid`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-same; err != nil {
		t.Fatal(err)
	}
	var pg *pgconn.PgError
	if err = <-conflict; !errors.As(err, &pg) || pg.Code != "23505" {
		t.Fatalf("expected replay conflict, got %v", err)
	}
}

func TestJournalAppendWithRestrictedWriter(t *testing.T) {
	pool := batchDatabase(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Creating the role inside the rolled-back transaction leaves no cluster state.
	defer tx.Rollback(context.Background())
	e := batchEvents(t, 1)[0].event
	resource, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	var epoch string
	if err := tx.QueryRow(ctx, `INSERT INTO audit_resource_epochs(resource_kind,resource_id,start_revision)
 VALUES('virtual_server',$1,1) RETURNING epoch_id::text`, resource).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	e.Access = &AccessContext{Tenant: "default", Classification: "resource", Origin: "virtual", Revision: 1, Domains: []AccessDomain{{Kind: "consumer", ResourceKind: "virtual_server", ResourceID: resource, EpochID: epoch}}}
	e.Ciphertext = []byte("encrypted fixture")
	e.PayloadExpiresAt = time.Now().Add(time.Hour)
	// The suffix is a locally generated hexadecimal UUID prefix.
	role := "journal_writer_" + resource[:8]
	if _, err := tx.Exec(ctx, `CREATE ROLE `+role+` NOLOGIN;
 GRANT USAGE ON SCHEMA public TO `+role+`;
 GRANT INSERT ON audit_events,audit_access_domains,audit_payloads TO `+role+`;
 GRANT SELECT(event_id,tenant_id,access_class,replay_digest) ON audit_events TO `+role+`;
 GRANT SELECT ON tenant_runtime_identity,audit_resource_epochs TO `+role+`;
 GRANT USAGE ON SEQUENCE audit_events_id_seq TO `+role+`;
 SET LOCAL ROLE `+role); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Insert(ctx, tx, e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJournalRejectsForgedHistoricalOwner(t *testing.T) {
	pool := batchDatabase(t)
	ctx := t.Context()
	var resource, owner, epoch string
	if err := pool.QueryRow(ctx, `INSERT INTO audit_resource_epochs
 (resource_kind,resource_id,owner_team_id,start_revision,end_revision)
 VALUES('virtual_server',gen_random_uuid(),gen_random_uuid(),1,2)
 RETURNING resource_id::text,owner_team_id::text,epoch_id::text`).Scan(&resource, &owner, &epoch); err != nil {
		t.Fatal(err)
	}
	e := batchEvents(t, 1)[0].event
	e.Access = &AccessContext{Tenant: "default", Classification: "resource", Origin: "virtual", Revision: 1,
		Domains: []AccessDomain{{Kind: "consumer", ResourceKind: "virtual_server", ResourceID: resource, EpochID: epoch}}}
	peer := batchEvents(t, 1)[0].event
	valid := *e.Access
	valid.Domains = append([]AccessDomain(nil), valid.Domains...)
	valid.Domains[0].OwnerTeamID = owner
	peer.Access = &valid
	wrongTenant := valid
	wrongTenant.Tenant = "foreign"
	for _, tc := range []struct {
		access  *AccessContext
		message string
	}{
		{e.Access, "audit domain does not match its recorded epoch and tenant"},
		{&wrongTenant, "audit context tenant does not match deployment"},
	} {
		bad := e
		bad.Access = tc.access
		err := appendJournal(ctx, pool, []Event{peer, bad}, true)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "23514" || pe.Message != tc.message {
			t.Fatalf("expected %q, got %v", tc.message, err)
		}
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE event_id IN ($1,$2)", peer.EventID, bad.EventID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial append: count=%d err=%v", count, err)
		}
	}
	// The failed append must leave the ID available for the correct snapshot,
	// even after the resource epoch has closed.
	e.Access.Domains[0].OwnerTeamID = owner
	if err := Persist(ctx, pool, e); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE audit_access_domains SET owner_team_id=NULL WHERE event_id=$1", e.EventID); err == nil {
		t.Fatal("rewrote historical owner")
	}
}

func TestOutcomeHeadroomUnderConcurrentPressure(t *testing.T) {
	d := &Durable{}
	const unit = int64(1 << 20)
	fill := func(stage string, want int64) {
		t.Helper()
		results := make(chan bool, 64)
		for range cap(results) {
			go func() { results <- d.reserve(stage, unit) }()
		}
		var accepted int64
		for range cap(results) {
			if <-results {
				accepted += unit
			}
		}
		if accepted != want {
			t.Fatalf("%s reserved %d, want %d", stage, accepted, want)
		}
	}
	fill("admission", strictQueueBytes-outcomeReserveBytes)
	if d.reserve("event", 1) {
		t.Fatal("standalone event used completion headroom")
	}
	fill("outcome", outcomeReserveBytes)
	if d.reserve("outcome", 1) || d.queuedBytes.Load() != strictQueueBytes {
		t.Fatal("exceeded total budget")
	}
	d.queuedBytes.Add(-strictQueueBytes)
	if !d.reserve("admission", unit) {
		t.Fatal("released capacity not reusable")
	}
}

func TestSaturatedJournalCanCompleteAdmittedWork(t *testing.T) {
	pool := batchDatabase(t)
	d := NewDurable(pool, nil)
	ctx := t.Context()
	e, err := d.Admit(ctx, Event{Method: "tools/call"})
	if err != nil {
		t.Fatal(err)
	}
	busy := strictQueueBytes - outcomeReserveBytes
	d.queuedBytes.Store(busy)
	if _, err = d.Admit(ctx, Event{Method: "tools/call"}); !errors.Is(err, errQueueFull) || d.Stats().BlockedAdmissions != 1 || d.Stats().FailedWrites != 1 {
		t.Fatal("saturated admission must fail on its first attempt", err, d.Stats())
	}
	e.Status = "ok"
	if err = d.Complete(ctx, e); err != nil {
		t.Fatal(err)
	}
	if d.queuedBytes.Load() != busy {
		t.Fatal("reservation leaked")
	}
	var n int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM audit_events").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestQueueAccountsForRetainedBytes(t *testing.T) {
	e := Event{}
	base := eventQueueBytes(e)
	e.Ciphertext = make([]byte, 1, 8192)
	e.ActorID = "actor"
	e.ConversationGroupID = "group"
	if eventQueueBytes(e)-base != 8192+10 {
		t.Fatal("retained bytes missing from queue accounting")
	}
}

// Hold every connection so the first flush cannot acknowledge its admission.
// A second wave must queue, then complete without losing or duplicating evidence.
func TestStrictQueueUnderPoolPressure(t *testing.T) {
	pool := batchDatabase(t)
	d := NewDurable(pool, nil)
	var release []func()
	defer func() {
		for _, f := range release {
			f()
		}
	}()
	for range pool.Stat().MaxConns() {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		release = append(release, c.Release)
	}
	const calls = 16
	done := make(chan error, calls)
	for range calls {
		go func() {
			e, err := d.Admit(t.Context(), Event{Method: "tools/call"})
			if err == nil {
				e.Status = "ok"
				err = d.Complete(t.Context(), e)
			}
			done <- err
		}()
	}
	waitAudit(t, func() bool {
		d.batchMu.Lock()
		defer d.batchMu.Unlock()
		return d.dequeued.Load()+int64(len(d.pendingBatch)) == calls
	})
	select {
	case err := <-done:
		t.Fatal("returned before storage was available", err)
	default:
	}
	for _, f := range release {
		f()
	}
	release = nil
	for range calls {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	s := d.Stats()
	if s.Dequeued != 2*calls || s.Batches == 0 || s.QueueWaitNanos <= 0 || s.PendingBytes != 0 || s.FailedOutcomes != 0 {
		t.Fatalf("pressure counters: %+v", s)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events a JOIN audit_events o USING(operation_id) WHERE a.stage='admission' AND o.stage='outcome'").Scan(&n); err != nil || n != calls {
		t.Fatal(n, err)
	}
}
