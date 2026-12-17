package delivery

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/logdiag"
)

type changes uint8

const (
	tools changes = 1 << iota
	resources
	prompts
)

type lists struct {
	tool, resource, template, prompt [32]byte
	supported                        changes
}

func visible(v config.VirtualServer) lists {
	caps := v.CatalogCapabilities()
	kinds := tools
	if caps.Resources != nil {
		kinds |= resources
	}
	if caps.Prompts != nil {
		kinds |= prompts
	}
	return lists{v.ListVersion("tool"), v.ListVersion("resource"), v.ListVersion("template"), v.ListVersion("prompt"), kinds}
}

// Each replica signals its own transitions, including convergence after another
// replica has already published. A global revision fence would lose that hint.
// Coalesce by kind (including A -> B -> A), never retain snapshots or artifacts.
type catalogQueue struct {
	mu       sync.Mutex
	current  map[string]lists
	revision int64
	dirty    map[string]changes
	initial  map[string]bool
	sweep    bool
	active   *publication // single maintenance consumer, independent of mu
}
type publication struct {
	revision int64
	current  map[string]lists
	dirty    map[string]changes
	slugs    []string
	initial  []string
	sweep    bool
	after    string
}

func (s *Store) ObserveCatalog(snap *config.Snapshot) {
	next := make(map[string]lists, len(snap.VirtualServers))
	for slug, v := range snap.VirtualServers {
		next[slug] = visible(v)
	}
	q := &s.catalog
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.dirty == nil {
		q.dirty = map[string]changes{}
	}
	for slug, n := range next {
		old, ok := q.current[slug]
		var d changes
		if !ok {
			// On startup/re-enable a surviving replay stream may have lost its last
			// prompt or resource while this replica was absent.
			d = tools | resources | prompts
		} else {
			if old.tool != n.tool {
				d |= tools
			}
			if old.resource != n.resource || old.template != n.template {
				d |= resources
			}
			if old.prompt != n.prompt {
				d |= prompts
			}
		}
		if d != 0 {
			q.dirty[slug] |= d
		}
	}
	for slug := range q.dirty {
		if _, ok := next[slug]; !ok {
			delete(q.dirty, slug)
		}
	}
	q.current = next
	q.revision = snap.Revision
}

// Most new streams need only a primary-key lookup. Bound pending IDs even
// during database outages and fall back to one sweep on overflow.
func (q *catalogQueue) opened(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sweep {
		return
	}
	if len(q.initial) >= 4096 {
		q.sweep = true
		q.initial = nil
		return
	}
	if q.initial == nil {
		q.initial = map[string]bool{}
	}
	q.initial[id] = true
}

func (q *catalogQueue) take() *publication {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.current == nil || (!q.sweep && len(q.initial) == 0 && len(q.dirty) == 0) {
		return nil
	}
	p := &publication{revision: q.revision, current: q.current, dirty: q.dirty, sweep: q.sweep, slugs: []string{}}
	for slug := range q.dirty {
		p.slugs = append(p.slugs, slug)
	}
	for id := range q.initial {
		p.initial = append(p.initial, id)
	}
	q.initial = nil
	q.sweep = false
	q.dirty = nil
	return p
}

// Advance only after commit. Waiting for a locked row (bounded by ctx) avoids
// permanently skipping it when moving the keyset cursor.
func (s *Store) publish(ctx context.Context) error {
	q := &s.catalog
	for {
		if q.active == nil {
			q.active = q.take()
		}
		p := q.active
		if p == nil {
			return nil
		}
		done, err := s.publishPage(ctx, p)
		if err != nil {
			return err
		}
		if done {
			q.active = nil
		}
	}
}

const pageSize = 100

type recipient struct {
	id, session, slug string
	initial           bool
}

func (s *Store) publishPage(ctx context.Context, p *publication) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	// Use a separate primary-key plan for the common new-stream-only case.
	const selectStreams = `SELECT m.id::text,m.session_id,s.virtual_server,m.last_revision=0
 FROM mcp_streams m JOIN sessions s ON s.id=m.session_id
 WHERE m.operation_id IS NULL AND NOT m.closed AND m.expires_at>now() AND s.terminated_at IS NULL
 AND m.id>coalesce($1::uuid,'00000000-0000-0000-0000-000000000000'::uuid) AND `
	const lockPage = ` ORDER BY m.id LIMIT $2 FOR UPDATE OF m`
	var rows pgx.Rows
	if len(p.slugs) == 0 && !p.sweep {
		rows, err = tx.Query(ctx, selectStreams+`m.last_revision=0 AND m.id=ANY($3::uuid[])`+lockPage, nullableID(p.after), pageSize, p.initial)
	} else {
		rows, err = tx.Query(ctx, selectStreams+`(s.virtual_server=ANY($3::text[]) OR (m.last_revision=0 AND ($4 OR m.id=ANY($5::uuid[]))))`+lockPage, nullableID(p.after), pageSize, p.slugs, p.sweep, p.initial)
	}
	if err != nil {
		return false, err
	}
	targets, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (recipient, error) {
		var t recipient
		err := r.Scan(&t.id, &t.session, &t.slug, &t.initial)
		return t, err
	})
	if err != nil {
		return false, err
	}
	var journal []audit.Event
	var ids, streams, updated, wake []string
	var payloads [][]byte
	for _, t := range targets {
		v, ok := p.current[t.slug]
		if !ok {
			continue
		}
		d := p.dirty[t.slug]
		if t.initial {
			d = v.supported
		}
		if d == 0 {
			continue
		}
		for _, m := range []struct {
			bit    changes
			method string
		}{{tools, "notifications/tools/list_changed"}, {resources, "notifications/resources/list_changed"}, {prompts, "notifications/prompts/list_changed"}} {
			if d&m.bit == 0 {
				continue
			}
			id := UUID()
			sealed, err := s.Box.SealBound([]byte(`{"jsonrpc":"2.0","method":"`+m.method+`"}`), id, "mcp.event")
			if err != nil {
				return false, err
			}
			ids = append(ids, id)
			streams = append(streams, t.id)
			payloads = append(payloads, sealed)
			journal = append(journal, audit.Event{Time: time.Now().UTC(), ActorType: "system", Action: "mcp.list_changed", Method: m.method, Target: t.session, Status: "ok", Stage: "event", Revision: p.revision})
		}
		updated = append(updated, t.id)
		wake = append(wake, t.session)
	}
	if len(updated) > 0 {
		if err := audit.InsertBatch(ctx, tx, journal); err != nil {
			return false, err
		}
		_, err = tx.Exec(ctx, `WITH added AS (
 INSERT INTO mcp_events(id,stream_id,payload)
 SELECT id::uuid,stream::uuid,payload FROM unnest($1::text[],$2::text[],$3::bytea[]) AS e(id,stream,payload)
 ) UPDATE mcp_streams SET last_revision=greatest($4::bigint,1) WHERE id=ANY($5::uuid[]) AND last_revision<greatest($4::bigint,1)`, ids, streams, payloads, p.revision, updated)
		if err != nil {
			return false, err
		}
		// A separate statement sees the newly inserted rows.
		_, err = tx.Exec(ctx, `DELETE FROM mcp_events WHERE seq IN (
 SELECT old.seq FROM unnest($1::uuid[]) AS t(id) CROSS JOIN LATERAL
 (SELECT seq FROM mcp_events WHERE stream_id=t.id ORDER BY seq DESC OFFSET 256) old)`, updated)
		if err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	for _, session := range wake {
		s.NotifyLocal(session)
	}
	if len(targets) > 0 {
		p.after = targets[len(targets)-1].id
	}
	return len(targets) < pageSize, nil
}
func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func (s *Store) Run(ctx context.Context) {
	var publication, cleanup logdiag.Dependency
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			bounded, cancel := context.WithTimeout(ctx, time.Second)
			if err := s.publish(bounded); ctx.Err() == nil {
				publication.Observe(ctx, slog.Default(), slog.LevelWarn, "catalog publication", err, "retry", true)
			}
			cancel()
			bounded, cancel = context.WithTimeout(ctx, time.Second)
			if err := s.Purge(bounded); ctx.Err() == nil {
				cleanup.Observe(ctx, slog.Default(), slog.LevelWarn, "delivery cleanup", err)
			}
			cancel()
		}
	}
}
