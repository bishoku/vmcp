//go:build auditbench

package e2e

import (
	"context"
	"strings"
	"testing"
)

// Replay the same real journal rows into logged scratch tables after timing.
// Compare heap layout and index write cost in isolation. No triggers, child
// inserts or application traffic are included. Roll back all scratch objects.
func measureJournalLayout(t *testing.T, e *env) {
	t.Helper()
	ctx := e.ctx
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	exec := func(q string) {
		t.Helper()
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(q string, args ...any) {
		t.Helper()
		if err := tx.QueryRow(ctx, q).Scan(args...); err != nil {
			t.Fatal(err)
		}
	}
	// Optimistic bound before charging a shared row, its key, index and joins.
	// Count only identical identity snapshots within the same operation.
	var repeated float64
	scan(`WITH groups AS (
 SELECT count(*) n, sum(pg_column_size(actor_type)+coalesce(pg_column_size(actor_id),0)+
 coalesce(pg_column_size(issuer),0)+coalesce(pg_column_size(subject),0)+
 coalesce(pg_column_size(agent_key),0)+coalesce(pg_column_size(client_ip),0)+
 pg_column_size(tenant_id)) bytes
 FROM audit_events WHERE operation_id IS NOT NULL
 GROUP BY operation_id,actor_type,actor_id,issuer,subject,agent_key,client_ip,tenant_id
 ) SELECT coalesce(sum(bytes*(n-1)/n)::float8/nullif(sum(n),0),0) FROM groups`, &repeated)
	t.Logf("LAYOUT repeated identity upper bound %.2f bytes/event before shared storage", repeated)
	var original, packed, coded string
	var columns, texts int
	// Pin the Phase 2 order so this comparison remains reproducible after packing.
	const phase2Order = "id,ts,virtual_server,agent_key,client_ip,method,tool,upstream,status,reason,duration_ms,redactions,subject,event_id,operation_id,request_id,trace_id,schema_version,actor_type,actor_id,issuer,action,target,config_revision,stage,tenant_id,audit_mode,policy_revision,scope,boundary,direction,parent_operation_id,payload_state,payload_original_bytes,payload_stored_bytes,payload_redactions,conversation_id,root_conversation_id,turn_id,conversation_group_id,correlation_status,replay_digest,access_class,access_origin"
	scan(`WITH attrs AS (SELECT *,array_position(string_to_array('`+phase2Order+`',','),attname::text) AS pos
 FROM pg_attribute WHERE attrelid='audit_events'::regclass AND attnum>0 AND NOT attisdropped)
 SELECT count(*),count(*) FILTER(WHERE atttypid='text'::regtype),
 string_agg(quote_ident(attname),',' ORDER BY pos),
 string_agg(quote_ident(attname),',' ORDER BY attlen<0,attlen DESC,pos),
 string_agg(CASE WHEN attname IN ('status','stage','audit_mode','scope','boundary','direction','payload_state','correlation_status','access_class','access_origin')
 THEN '0::smallint AS '||quote_ident(attname) ELSE quote_ident(attname) END,',' ORDER BY pos)
 FROM attrs`, &columns, &texts, &original, &packed, &coded)
	if original != phase2Order {
		t.Fatal("update layout comparison for changed columns")
	}
	var stats string
	scan(`SELECT json_object_agg(attname,json_build_array(avg_width,null_frac,n_distinct))::text
 FROM pg_stats WHERE tablename='audit_events' AND schemaname=current_schema()`, &stats)
	t.Logf("LAYOUT column stats [width,null fraction,distinct estimate] %s", stats)
	var indexes []string
	scan(`SELECT array_agg('CREATE '||CASE WHEN indisunique THEN 'UNIQUE ' ELSE '' END||'INDEX ON layout_probe'||substring(pg_get_indexdef(indexrelid) from ' USING .*') ORDER BY indexrelid)
 FROM pg_index WHERE indrelid='audit_events'::regclass AND indexrelid IS DISTINCT FROM to_regclass('audit_events_ts_idx')`, &indexes)
	t.Logf("LAYOUT columns=%d text=%d indexes_without_ts=%d", columns, texts, len(indexes))
	// The coded projection estimates heap width only. Constant codes do not
	// preserve semantics, so it is excluded from indexed and latency comparisons.
	for _, v := range []struct {
		name, projection string
		indexed, ts      bool
	}{
		{"original_ts", original, true, true}, {"original", original, true, false}, {"packed", packed, true, false}, {"codes_size_only", coded, false, false},
	} {
		exec("CREATE TABLE layout_probe AS SELECT " + v.projection + " FROM audit_events WITH NO DATA")
		if v.indexed {
			for _, def := range indexes {
				exec(def)
			}
			if v.ts {
				exec("CREATE INDEX ON layout_probe(ts DESC)")
			}
		}
		var start string
		scan("SELECT pg_current_wal_insert_lsn()::text", &start)
		exec("INSERT INTO layout_probe SELECT " + v.projection + " FROM audit_events ORDER BY id")
		var wal int64
		if err := tx.QueryRow(ctx, "SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(),$1)::bigint", start).Scan(&wal); err != nil {
			t.Fatal(err)
		}
		var n, heap, idx int64
		var avg float64
		scan(`SELECT count(*),avg(pg_column_size(p)),pg_relation_size('layout_probe'),pg_indexes_size('layout_probe') FROM layout_probe p`, &n, &avg, &heap, &idx)
		t.Logf("LAYOUT %s rows=%d tuple=%.2f heap=%.2f index=%.2f wal=%.2f", v.name, n, avg, float64(heap)/float64(n), float64(idx)/float64(n), float64(wal)/float64(n))
		if v.name == "packed" {
			exec("ANALYZE layout_probe")
			var plan string
			scan("EXPLAIN (FORMAT JSON) SELECT id FROM layout_probe ORDER BY ts DESC LIMIT 50", &plan)
			t.Logf("LAYOUT newest plan %s", strings.Join(strings.Fields(plan), " "))
		}
		exec("DROP TABLE layout_probe")
	}
}
