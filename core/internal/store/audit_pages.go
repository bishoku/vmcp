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
 ), parents AS (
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
 ), heads AS (SELECT root,max(id) AS newest FROM members GROUP BY root),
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
