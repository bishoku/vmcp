//go:build auditbench

package audit

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Run separately from latency tests. Only the disposable database and this
// connection enable instrumentation. Never reset cluster-wide statistics.
func TestJournalServerWork(t *testing.T) {
	if os.Getenv("VMCP_AUDIT_SERVER_STATS") != "1" {
		t.Skip("requires disposable PostgreSQL with pg_stat_statements preloaded")
	}
	pool := batchDatabase(t)
	ctx := t.Context()
	c, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	for _, q := range []string{"CREATE EXTENSION IF NOT EXISTS pg_stat_statements", "SET pg_stat_statements.track='all'", "SET track_functions='all'"} {
		if _, err := c.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	resource, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	var epoch string
	if err = c.QueryRow(ctx, `INSERT INTO audit_resource_epochs(resource_kind,resource_id,start_revision) VALUES('virtual_server',$1,1) RETURNING epoch_id::text`, resource).Scan(&epoch); err != nil {
		t.Fatal(err)
	}
	access := &AccessContext{Tenant: "default", Classification: "resource", Origin: "virtual", Revision: 1, Domains: []AccessDomain{{Kind: "consumer", ResourceKind: "virtual_server", ResourceID: resource, EpochID: epoch}}}
	appendN := func(n int) {
		events := make([]Event, n)
		for i, r := range batchEvents(t, n) {
			events[i] = r.event
			events[i].Access = access
		}
		if err := appendJournal(ctx, c, events, true); err != nil {
			t.Fatal(err)
		}
	}
	type sample struct{ commits, outer, nested, commitTrigger, tenantTrigger, domainTrigger int64 }
	read := func() sample {
		if _, err := c.Exec(ctx, "SELECT pg_stat_force_next_flush()"); err != nil {
			t.Fatal(err)
		}
		var s sample
		err := c.QueryRow(ctx, `SELECT
   (SELECT xact_commit FROM pg_stat_database WHERE datname=current_database()),
   coalesce(sum(calls) FILTER(WHERE toplevel AND query LIKE 'WITH fresh AS%'),0),
   coalesce(sum(calls) FILTER(WHERE NOT toplevel),0),
   (SELECT calls FROM pg_stat_user_functions WHERE funcname='require_audit_commit'),
   (SELECT calls FROM pg_stat_user_functions WHERE funcname='validate_audit_tenant'),
   (SELECT calls FROM pg_stat_user_functions WHERE funcname='validate_audit_domain')
   FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database())`, pgx.QueryExecModeExec).Scan(&s.commits, &s.outer, &s.nested, &s.commitTrigger, &s.tenantTrigger, &s.domainTrigger)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, n := range []int{1, 64} {
		appendN(n) // warm the same statement shape and trigger plans
		before := read()
		appendN(n)
		after := read()
		// The preceding snapshot and the second forced flush each commit once.
		delta := sample{after.commits - before.commits - 2, after.outer - before.outer, after.nested - before.nested, after.commitTrigger - before.commitTrigger, after.tenantTrigger - before.tenantTrigger, after.domainTrigger - before.domainTrigger}
		t.Logf("events=%d %+v", n, delta)
		if delta.commits != 1 || delta.outer != 1 || delta.nested == 0 || delta.commitTrigger != 1 || delta.tenantTrigger != int64(n) || delta.domainTrigger != int64(n) {
			t.Fatal("unexpected server work")
		}
	}
}
