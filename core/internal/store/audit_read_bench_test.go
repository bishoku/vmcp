//go:build auditbench

package store

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/authz"
	"github.com/bishoku/vmcp/core/internal/testdb"
	"github.com/jackc/pgx/v5"
)

// Capture the real reader statement for EXPLAIN outside the timed samples.
type readProbe struct {
	dbtx
	sql   string
	args  []any
	calls int
}

func (p *readProbe) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	p.sql, p.args = sql, args
	p.calls++
	return p.dbtx.Query(ctx, sql, args...)
}

func TestAuditReadLoad(t *testing.T) {
	if os.Getenv("VMCP_AUDIT_READ_BENCH") != "1" {
		t.Skip("opt-in large journal")
	}
	ctx := t.Context()
	url := testdb.New(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	n := 100000
	if v := os.Getenv("VMCP_AUDIT_READ_ROWS"); v != "" {
		n, err = strconv.Atoi(v)
		if err != nil || n < 1000 || n%40 != 0 {
			t.Fatal("rows must be a multiple of 40 >= 1000")
		}
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO audit_resource_epochs(resource_kind,resource_id,start_revision) VALUES('virtual_server',gen_random_uuid(),1)")
	// Bound the pending trigger work during larger fixture loads.
	for start := 0; start < n; start += 100000 {
		end := min(start+100000, n)
		exec(`INSERT INTO audit_events(virtual_server,method,status,stage,scope,operation_id,parent_operation_id,request_id,conversation_group_id,conversation_id,access_class,access_origin,config_revision)
 SELECT 'vs','tools/call',CASE WHEN i%2=0 THEN 'started' ELSE 'ok' END,
 CASE WHEN i%2=0 THEN 'admission' ELSE 'outcome' END,
 CASE WHEN i%4<2 THEN 'virtual' ELSE 'upstream' END,md5((i/2)::text)::uuid,
 CASE WHEN i%4>=2 THEN md5((i/4*2)::text)::uuid END,md5((i/4)::text)::uuid,
 'g'||(i/40),'c'||(i/4),'resource','virtual',1 FROM generate_series($1::int,$2::int-1) i`, start, end)
		exec(`INSERT INTO audit_access_domains(event_id,domain_kind,resource_kind,resource_id,epoch_id)
 SELECT a.event_id,'consumer',e.resource_kind,e.resource_id,e.epoch_id FROM audit_events a CROSS JOIN audit_resource_epochs e WHERE a.id>$1 AND a.id<=$2`, start, end)
	}
	exec("ANALYZE audit_events; ANALYZE audit_access_domains")
	who := authz.Principal{Kind: "oidc", Issuer: "https://idp", ID: "reader"}
	policy := authz.Policy{Tenant: "default", Revision: 1, Roles: []authz.Role{{ID: "reader", Permissions: []string{"audit.events.read", "audit.identities.read"}}}, Assignments: []authz.Assignment{{ID: "grant", RoleID: "reader", Principal: who, Scope: authz.Scope{Kind: "tenant"}, Enabled: true}}}
	ctx = WithAuditPolicy(ctx, policy, who)
	var op, req string
	if err := pool.QueryRow(ctx, "SELECT operation_id::text,request_id::text FROM audit_events WHERE id=1").Scan(&op, &req); err != nil {
		t.Fatal(err)
	}
	var size int64
	if err := pool.QueryRow(ctx, "SELECT pg_indexes_size('audit_events')").Scan(&size); err != nil {
		t.Fatal(err)
	}
	t.Logf("rows=%d index_bytes=%d", n, size)
	for _, tc := range []struct {
		name    string
		f       AuditFilter
		grouped bool
		want    int
	}{
		{"latest", AuditFilter{}, false, 10}, {"cursor", AuditFilter{BeforeID: int64(n / 2)}, false, 10},
		{"request", AuditFilter{RequestID: req}, false, 4}, {"linked", AuditFilter{OperationID: op}, false, 4},
		{"activity", AuditFilter{Activity: "virtual"}, false, 10},
		{"groups", AuditFilter{}, true, 10}, {"groups_cursor", AuditFilter{BeforeID: int64(n / 2)}, true, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &readProbe{dbtx: pool}
			reader := &Tx{q: probe}
			var samples []time.Duration
			for i := 0; i < 101; i++ {
				start := time.Now()
				var count int
				var err error
				if tc.grouped {
					rows, _, e := reader.ListAuditConversations(ctx, tc.f, 10)
					count, err = len(rows), e
				} else {
					rows, _, e := reader.ListAudit(ctx, tc.f, 10)
					count, err = len(rows), e
					// On the Phase 3 checkout include the separate capability lookup.
					if os.Getenv("VMCP_AUDIT_READ_BASELINE") == "1" && err == nil {
						ids := make([]string, len(rows))
						for j := range rows {
							ids[j] = rows[j].EventID
						}
						sql, args := probe.sql, probe.args
						access, lookupErr := auditAccessBatch(ctx, probe, ids)
						if lookupErr != nil || len(access) != len(ids) {
							t.Fatalf("access lookup: %v", lookupErr)
						}
						probe.sql, probe.args = sql, args
					}
				}
				elapsed := time.Since(start)
				if err != nil || count != tc.want {
					t.Fatalf("count=%d err=%v", count, err)
				}
				if i > 0 {
					samples = append(samples, elapsed)
				}
			}
			wantSQL := 101
			if !tc.grouped && os.Getenv("VMCP_AUDIT_READ_BASELINE") == "1" {
				wantSQL *= 2
			}
			if probe.calls != wantSQL {
				t.Fatalf("reader SQL=%d want %d", probe.calls, wantSQL)
			}
			slices.Sort(samples)
			t.Logf("sql=%d/101 p50=%v p95=%v p99=%v", probe.calls, samples[49], samples[94], samples[98])
			rows, err := pool.Query(ctx, "EXPLAIN (ANALYZE,BUFFERS,TIMING OFF) "+probe.sql, probe.args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					t.Fatal(err)
				}
				t.Log(line)
			}
			if rows.Err() != nil {
				t.Fatal(rows.Err())
			}
		})
	}

	// A separate mixed phase keeps writer sample count fixed. One reader asks
	// for the latest conversation page continuously while the writer appends.
	t.Run("mixed", func(t *testing.T) {
		var resource, epoch string
		if err := pool.QueryRow(ctx, "SELECT resource_id::text,epoch_id::text FROM audit_resource_epochs LIMIT 1").Scan(&resource, &epoch); err != nil {
			t.Fatal(err)
		}
		access := &audit.AccessContext{Tenant: "default", Classification: "resource", Origin: "virtual", Revision: 1, Domains: []audit.AccessDomain{{Kind: "consumer", ResourceKind: "virtual_server", ResourceID: resource, EpochID: epoch}}}
		stop := make(chan struct{})
		done := make(chan error, 1)
		pages := 0
		go func() {
			for {
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
				if _, _, err := (&Tx{q: pool}).ListAuditConversations(ctx, AuditFilter{}, 10); err != nil {
					done <- err
					return
				}
				pages++
			}
		}()
		defer func() {
			close(stop)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if pages == 0 {
				t.Fatal("no concurrent reads")
			}
			t.Logf("concurrent pages=%d", pages)
		}()
		var writes []time.Duration
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 1000; i++ {
			<-ticker.C
			id, err := audit.NewID()
			if err != nil {
				t.Fatal(err)
			}
			e := audit.Event{OperationID: id, RequestID: id, Stage: "admission", Status: "started", Method: "tools/call", Scope: "virtual", Revision: 1, Access: access}
			start := time.Now()
			if err := audit.Persist(ctx, pool, e); err != nil {
				t.Fatal(err)
			}
			writes = append(writes, time.Since(start))
		}
		slices.Sort(writes)
		t.Logf("writer p50=%v p95=%v p99=%v", writes[499], writes[949], writes[989])
	})
}
