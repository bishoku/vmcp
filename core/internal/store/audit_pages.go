package store

import (
	"context"
	"strings"
)

// Counts use exactly the same tenant, metadata and identity predicates as reads.
// Existing cursor clients never pay for a count.
func (t *Tx) CountAudit(ctx context.Context, f AuditFilter, conversations bool) (int64, error) {
	where, args := auditWhere(ctx, f, false)
	expr := "count(*)"
	if conversations {
		expr = "count(DISTINCT conversation_group_id)"
		where = append(where, "conversation_group_id<>''")
	}
	var total int64
	err := t.q.QueryRow(ctx, "SELECT "+expr+" FROM audit_events WHERE "+strings.Join(where, " AND "), args...).Scan(&total)
	return total, err
}

// Resolve only explicit links among matching, authorized records. Carry narrow
// keys through grouping and fetch metadata only for the selected operation page.
// UNION bounds recursion even for malformed cyclic links.
func (t *Tx) AuditOperationPage(ctx context.Context, f AuditFilter, limit int) ([]AuditEvent, int64, error) {
	where, args := auditWhere(ctx, f, false)
	query := `WITH RECURSIVE visible AS MATERIALIZED (
 SELECT id,operation_id,parent_operation_id FROM audit_events WHERE ` + strings.Join(where, " AND ") + `
 )` + operationGroups + `,
 page AS (SELECT root FROM heads ORDER BY newest DESC LIMIT ` + args.bind(limit) + ` OFFSET ` + args.bind(f.Offset) + `)
 SELECT (SELECT count(*) FROM heads),ARRAY(SELECT m.id FROM members m JOIN page USING(root))`
	var ids []int64
	var total int64
	if err := t.q.QueryRow(ctx, query, args...).Scan(&total, &ids); err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return []AuditEvent{}, total, nil
	}
	f.ids = ids
	f.Offset = 0
	items, _, err := t.ListAudit(ctx, f, len(ids))
	return items, total, err
}

const operationGroups = `, parents AS (
 SELECT DISTINCT ON(operation_id) operation_id,parent_operation_id FROM visible
 WHERE operation_id IS NOT NULL AND parent_operation_id IS NOT NULL ORDER BY operation_id,id
 ), chain(origin,node) AS (
 SELECT DISTINCT coalesce(operation_id,parent_operation_id),coalesce(operation_id,parent_operation_id) FROM visible
 UNION
 SELECT c.origin,p.parent_operation_id FROM chain c JOIN parents p ON p.operation_id=c.node
 ), roots AS (
 SELECT origin,coalesce(min(node::text) FILTER(WHERE p.operation_id IS NULL),min(node::text)) AS root
 FROM chain c LEFT JOIN parents p ON p.operation_id=c.node GROUP BY origin
 ), members AS (
 SELECT v.id,coalesce(r.root,v.id::text) AS root FROM visible v
 LEFT JOIN roots r ON r.origin=coalesce(v.operation_id,v.parent_operation_id)
 ), heads AS (SELECT root,max(id) AS newest FROM members GROUP BY root)`

// OperationCursor pins the newest visible event while paging by group head.
type OperationCursor struct{ Snapshot, Before int64 }

// ListAuditOperations expands only components touched by recent candidates.
// Apply the cursor to heads, never to links: a child on an earlier page may
// have a much older parent. Keep every visibility and search predicate on
// both sides of the traversal, including when a parent itself is invisible.
func (t *Tx) ListAuditOperations(ctx context.Context, f AuditFilter, cursor OperationCursor, limit int) ([]AuditEvent, OperationCursor, error) {
	where, args := auditWhere(ctx, f, true)
	boundary := ""
	if cursor.Before > 0 {
		where = append(where, "id <= "+args.bind(cursor.Snapshot))
		boundary = " WHERE id < " + args.bind(cursor.Before)
	} else if f.From != nil && f.To != nil && f.OperationID == "" && f.TraceID == "" && f.RequestID == "" && f.EventID == "" {
		// Historical windows can otherwise walk every newer primary key.
		// OFFSET 0 lets the (ts,id) index supply the window before computing
		// the ceiling, even when timestamps and IDs arrive out of order.
		boundary = " WHERE id <= (SELECT max(id) FROM (SELECT id FROM audit_events WHERE ts >= " + args.bind(*f.From) + " AND ts < " + args.bind(*f.To) + " OFFSET 0) window_ids)"
	}
	// Four events per simple call. Grow the candidate window for larger
	// components until we have a lookahead group or exhaust matching rows.
	window := 4 * (limit + 1)
	size := args.bind(window)
	count := args.bind(limit + 1)
	query := `WITH RECURSIVE eligible AS NOT MATERIALIZED (
 SELECT id,operation_id,parent_operation_id,stage FROM audit_events WHERE ` + strings.Join(where, " AND ") + `
 ), seeds AS MATERIALIZED (
 SELECT id,operation_id,parent_operation_id FROM eligible` + boundary + ` ORDER BY id DESC LIMIT ` + size + `
 ), visible(id,operation_id,parent_operation_id) AS (
 SELECT * FROM seeds
 UNION
 SELECT linked.* FROM visible v
 CROSS JOIN LATERAL (VALUES(v.operation_id),(v.parent_operation_id)) k(node)
 CROSS JOIN LATERAL (
   SELECT id,operation_id,parent_operation_id FROM eligible
   WHERE operation_id=k.node AND stage IN ('admission','outcome')
   UNION ALL
   SELECT id,operation_id,parent_operation_id FROM eligible
   WHERE operation_id=k.node AND stage NOT IN ('admission','outcome')
   UNION ALL
   SELECT id,operation_id,parent_operation_id FROM eligible WHERE parent_operation_id=k.node
   OFFSET 0
 ) linked WHERE k.node IS NOT NULL
 )` + operationGroups + `,
 selected AS (SELECT h.* FROM heads h JOIN seeds s ON s.id=h.newest ORDER BY newest DESC LIMIT ` + count + `)
 SELECT (SELECT count(*) FROM seeds),ARRAY(SELECT newest FROM selected ORDER BY newest DESC),
 ARRAY(SELECT m.id FROM members m JOIN (SELECT root FROM selected ORDER BY newest DESC LIMIT (` + count + `::int - 1)) p USING(root))`
	var ids, heads []int64
	for {
		var n int
		if err := t.q.QueryRow(ctx, query, args...).Scan(&n, &heads, &ids); err != nil {
			return nil, OperationCursor{}, err
		}
		if len(heads) > limit || n < window {
			break
		}
		window *= 2
		args[len(args)-2] = window
	}
	next := OperationCursor{}
	if len(heads) > limit {
		next = OperationCursor{Snapshot: cursor.Snapshot, Before: heads[limit-1]}
		if next.Snapshot == 0 {
			next.Snapshot = heads[0]
		}
	}
	if len(ids) == 0 {
		return []AuditEvent{}, next, nil
	}
	f.ids = ids
	items, _, err := t.ListAudit(ctx, f, len(ids))
	return items, next, err
}
