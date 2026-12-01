package controlplane

import (
	"context"
	"errors"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"sync"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/delivery"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/jackc/pgx/v5"
)

// RunDiscovery reconciles queued list changes and polls enabled catalogs as a fallback.
// Each control-plane instance has two workers; SQL leases prevent duplicate ownership.
func (s *Server) RunDiscovery(ctx context.Context) {
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer lifecycle.Guard(ctx, "discovery worker")
			defer wg.Done()
			s.discoveryWorker(ctx)
		}()
	}
	defer wg.Wait()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = s.enqueueDiscovery(bounded)
			cancel()
		}
	}
}
func (s *Server) discoveryWorker(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.discoverOne(ctx)
		}
	}
}
func (s *Server) discoverOne(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 65*time.Second)
	defer cancel()
	owner := delivery.UUID()
	var id, slug string
	var requested time.Time
	err := s.Store.Pool.QueryRow(ctx, `UPDATE mcp_discovery_requests q SET lease_owner=$1,lease_until=now()+interval '90 seconds' FROM upstreams u WHERE q.upstream_id=u.id AND q.upstream_id=(SELECT upstream_id FROM mcp_discovery_requests WHERE lease_until IS NULL OR lease_until<now() ORDER BY requested_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING q.upstream_id::text,u.slug,q.requested_at`, owner).Scan(&id, &slug, &requested)
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		return
	}
	ctx, span := otel.Tracer("vmcp/control").Start(ctx, "upstream catalog discovery")
	defer span.End()
	revision, err := store.Revision(ctx, s.Store.Pool)
	if err != nil {
		return
	}
	conn, connErr := s.Store.Reader().UpstreamConnInfo(ctx, slug)
	if connErr == nil && (conn.Kind == "rest" || conn.Kind == "local") {
		_, _ = s.Store.Pool.Exec(ctx, `DELETE FROM mcp_discovery_requests WHERE upstream_id=$1::uuid`, id)
		return
	}
	// Routine network probes are operational work, not audit lifecycles.
	// Only a committed catalog change is recorded below.
	outcome, phase := "error", "probe"
	defer func() {
		span.SetAttributes(attribute.String("vmcp.outcome", outcome), attribute.String("vmcp.phase", phase))
		s.Metrics.Background("discovery", outcome)
	}()
	var changes store.DiscoveryChanges
	err = connErr
	if err == nil {
		probeCtx, probeCancel := context.WithTimeout(ctx, 55*time.Second)
		result, probeErr := probeAny(probeCtx, append([]string{conn.URL}, conn.FallbackURLs...), conn.Transport, conn.Headers, conn.TLS, conn.OAuth)
		probeCancel()
		err = probeErr
		if err == nil {
			phase = "commit"
			err = s.commitDiscovery(ctx, revision, slug, result, &changes)
		}
	}
	completion, done := context.WithTimeout(context.WithoutCancel(ctx), audit.WriteTimeout)
	defer done()
	if err == nil {
		outcome = "unchanged"
		if !changes.Empty() {
			outcome = "changed"
		}
		if s.Log != nil {
			s.Log.DebugContext(ctx, "background discovery completed", "upstream", slug, "outcome", outcome)
		}
	} else {
		if ctx.Err() != nil {
			outcome = "cancelled"
		}
		if s.Log != nil {
			s.Log.WarnContext(ctx, "background discovery failed", "upstream", slug, "outcome", outcome, "phase", phase)
		}
	}
	if err == nil {
		_, _ = s.Store.Pool.Exec(completion, `DELETE FROM mcp_discovery_requests WHERE upstream_id=$1 AND lease_owner=$2 AND requested_at=$3`, id, owner, requested)
		// A notification arriving during discovery must get a fresh reconciliation.
		_, _ = s.Store.Pool.Exec(completion, `UPDATE mcp_discovery_requests SET lease_owner=NULL,lease_until=NULL WHERE upstream_id=$1 AND lease_owner=$2`, id, owner)
	} else {
		_, _ = s.Store.Pool.Exec(completion, `UPDATE mcp_discovery_requests SET lease_owner=NULL,lease_until=now()+interval '5 seconds' WHERE upstream_id=$1 AND lease_owner=$2`, id, owner)
	}
}

func (s *Server) enqueueDiscovery(ctx context.Context) error {
	_, err := s.Store.Pool.Exec(ctx, `INSERT INTO mcp_discovery_requests(upstream_id)
 SELECT u.id FROM upstreams u LEFT JOIN upstream_status status ON status.upstream_id=u.id
 WHERE u.kind='mcp' AND u.enabled AND (status.last_refresh_at IS NULL OR status.last_refresh_at<now()-interval '30 seconds')
 ON CONFLICT(upstream_id) DO NOTHING`)
	return err
}

func (s *Server) commitDiscovery(ctx context.Context, revision int64, slug string, result *probeResult, changes *store.DiscoveryChanges) error {
	settings, err := store.LoadAuditSettings(ctx, s.Store.Pool)
	if err != nil {
		return err
	}
	recorder := s.auditRecorder()
	recorder.SetSettings(settings)
	event := recorder.Pin(audit.Event{Time: time.Now().UTC(), ActorType: "system", ActorID: "discovery", Action: "upstream.catalog_changed", Method: "upstream.discovery", Target: "upstream:" + slug, Upstream: slug, Scope: "system", Boundary: "system", Policy: &settings})
	return s.Store.Do(audit.WithOperation(ctx, recorder, event), func(tx *store.Tx) error {
		current, err := tx.Revision(ctx)
		if err != nil {
			return err
		}
		if current != revision {
			return errors.New("configuration changed during discovery")
		}
		*changes, err = tx.ReplaceDiscovery(ctx, slug, result.Tools, result.Catalog, time.Now().UTC(), event)
		return err
	})
}
