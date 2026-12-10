package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type ManagementChange struct {
	ID               int64           `json:"id,string"`
	ChangedAt        time.Time       `json:"changedAt"`
	ActorKey         string          `json:"actorKey"`
	Actor            json.RawMessage `json:"actor"`
	ResourceType     string          `json:"resourceType"`
	ResourceID       string          `json:"resourceId"`
	ResourceName     string          `json:"resourceName"`
	Action           string          `json:"action"`
	OperationID      string          `json:"operationId"`
	AuditOperationID *string         `json:"auditOperationId,omitempty"`
	Changes          json.RawMessage `json:"changes,omitempty"`
}

type ManagementFilter struct {
	Slug                                                    string
	ActorKey, ResourceType, ResourceID, Action, OperationID string
	From, Until                                             *time.Time
	Through                                                 int64
	Offset                                                  int64
	Limit                                                   int
}
type ManagementPage struct {
	Items   []ManagementChange `json:"items"`
	Total   int64              `json:"total"`
	Through int64              `json:"through,string"`
}

const managementColumns = "id,changed_at,actor_key,actor,resource_type,resource_id,resource_name,action,operation_id::text,audit_operation_id::text"

func scanManagement(row pgx.Row, detail bool) (ManagementChange, error) {
	var c ManagementChange
	fields := []any{&c.ID, &c.ChangedAt, &c.ActorKey, &c.Actor, &c.ResourceType, &c.ResourceID, &c.ResourceName, &c.Action, &c.OperationID, &c.AuditOperationID}
	if detail {
		fields = append(fields, &c.Changes)
	}
	err := row.Scan(fields...)
	return c, err
}

func (s *Store) ManagementDetail(ctx context.Context, id int64) (ManagementChange, error) {
	return scanManagement(s.Pool.QueryRow(ctx, "SELECT "+managementColumns+",changes FROM management_changes WHERE id=$1", id), true)
}

// Keep count and page on the same snapshot. The high water mark also
// excludes newer configuration writes when navigating numbered pages.
func (s *Store) ManagementHistory(ctx context.Context, f ManagementFilter) (ManagementPage, error) {
	p := ManagementPage{Items: []ManagementChange{}, Through: f.Through}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 50 || f.Offset < 0 || f.Through < 0 {
		return p, errors.New("invalid history pagination")
	}
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if p.Through == 0 {
			if err := tx.QueryRow(ctx, "SELECT coalesce(max(id),0) FROM management_changes").Scan(&p.Through); err != nil {
				return err
			}
		}
		args := []any{p.Through}
		terms := []string{"id <= $1"}
		add := func(expr string, v any) {
			args = append(args, v)
			terms = append(terms, fmt.Sprintf("%s $%d", expr, len(args)))
		}
		for _, kv := range [][2]string{{"resource_type", f.ResourceType}, {"resource_id", f.ResourceID}, {"action", f.Action}, {"operation_id", f.OperationID}} {
			if kv[1] != "" {
				add(kv[0]+" =", kv[1])
			}
		}
		if f.ActorKey != "" {
			args = append(args, f.ActorKey)
			n := len(args)
			terms = append(terms, fmt.Sprintf("(actor_key=$%[1]d OR actor->>'subject'=$%[1]d OR actor->>'prefix'=$%[1]d)", n))
		}
		if f.Slug != "" {
			args = append(args, f.Slug)
			n := len(args)
			up := fmt.Sprintf("(resource_type='upstream' AND resource_id=(SELECT id::text FROM upstreams WHERE slug=$%d))", n)
			vs := fmt.Sprintf("(resource_type='virtual-server' AND resource_id=(SELECT id::text FROM virtual_servers WHERE slug=$%d))", n)
			switch f.ResourceType {
			case "upstream":
				terms = append(terms, up)
			case "virtual-server":
				terms = append(terms, vs)
			default:
				terms = append(terms, "("+up+" OR "+vs+")")
			}
		}
		if f.From != nil {
			add("changed_at >=", *f.From)
		}
		if f.Until != nil {
			add("changed_at <", *f.Until)
		}
		where := " FROM management_changes WHERE " + strings.Join(terms, " AND ")
		if err := tx.QueryRow(ctx, "SELECT count(*)"+where, args...).Scan(&p.Total); err != nil {
			return err
		}
		query := "SELECT " + managementColumns + where + fmt.Sprintf(" ORDER BY changed_at DESC,id DESC LIMIT %d OFFSET %d", f.Limit, f.Offset)
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanManagement(rows, false)
			if err != nil {
				return err
			}
			p.Items = append(p.Items, c)
		}
		return rows.Err()
	})
	return p, err
}
