package controlplane

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/store"
)

// RunDiscovery reconciles queued list changes and polls enabled catalogs as a fallback.
// Each control-plane instance has two workers; SQL leases prevent duplicate ownership.
func (s *Server) RunDiscovery(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	enqueue := time.NewTicker(30 * time.Second)
	defer enqueue.Stop()
	slots := make(chan struct{}, 2)
	for {
		select {
		case <-ctx.Done():
			return
		case <-enqueue.C:
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = s.enqueueDiscovery(bounded)
			cancel()
		case <-tick.C:
			for _, job := range s.claimDiscovery(ctx, cap(slots)-len(slots)) {
				slots <- struct{}{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-slots }()
					defer lifecycle.Guard(ctx, "discovery worker")
					s.runDiscovery(ctx, job)
				}()
			}
		}
	}
}

type discoveryJob struct {
	owner, id, slug string
	requested       time.Time
	revision        int64
}

// Claim only as many leases as can start immediately. Read the revision in
// the same snapshot as the slug. The commit still checks the revision.
func (s *Server) claimDiscovery(parent context.Context, limit int) []discoveryJob {
	if limit <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	rows, err := s.Store.Pool.Query(ctx, `WITH due AS (
 SELECT upstream_id FROM mcp_discovery_requests
 WHERE lease_until IS NULL OR lease_until<now()
 ORDER BY requested_at,upstream_id LIMIT $1 FOR UPDATE SKIP LOCKED)
 UPDATE mcp_discovery_requests q SET lease_owner=gen_random_uuid(),lease_until=now()+interval '90 seconds'
 FROM due JOIN upstreams u ON u.id=due.upstream_id
 WHERE q.upstream_id=due.upstream_id
 RETURNING q.lease_owner::text,q.upstream_id::text,u.slug,q.requested_at,(SELECT revision FROM config_revision)`, limit)
	if err != nil {
		return nil
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (discoveryJob, error) {
		var j discoveryJob
		err := r.Scan(&j.owner, &j.id, &j.slug, &j.requested, &j.revision)
		return j, err
	})
	if err != nil {
		return nil
	}
	return jobs
}

func (s *Server) discoverOne(ctx context.Context) {
	for _, job := range s.claimDiscovery(ctx, 1) {
		s.runDiscovery(ctx, job)
	}
}

// The slug must come from a claimed job or an existing upstream lookup.
func startDiscovery(ctx context.Context, slug, trigger string) (context.Context, trace.Span) {
	return otel.Tracer("vmcp/control").Start(ctx, "Discover: "+slug, trace.WithAttributes(
		attribute.String("vmcp.upstream", slug), attribute.String("vmcp.discovery.trigger", trigger)))
}

func (s *Server) runDiscovery(parent context.Context, job discoveryJob) {
	ctx, cancel := context.WithTimeout(parent, 65*time.Second)
	defer cancel()
	owner, id, slug, requested, revision := job.owner, job.id, job.slug, job.requested, job.revision
	ctx, span := startDiscovery(ctx, slug, "background")
	defer span.End()
	conn, connErr := s.Store.Reader().UpstreamConnInfo(ctx, slug)
	if connErr == nil && (conn.Kind == "rest" || conn.Kind == "local" || conn.Kind == "composite_rest") {
		_, _ = s.Store.Pool.Exec(ctx, `DELETE FROM mcp_discovery_requests WHERE upstream_id=$1::uuid AND lease_owner=$2`, id, owner)
		return
	}
	// Routine network probes are operational work, not audit lifecycles.
	// Only a committed catalog change is recorded below.
	outcome, phase := "error", "probe"
	defer func() {
		span.SetAttributes(attribute.String("vmcp.outcome", outcome), attribute.String("vmcp.phase", phase))
		if outcome == "error" {
			span.SetStatus(codes.Error, "discovery failed")
		}
		s.Metrics.Background("discovery", outcome)
	}()
	var changes store.DiscoveryChanges
	err := connErr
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
			s.Log.WarnContext(ctx, "background discovery failed", "err", err, "upstream", slug, "outcome", outcome, "phase", phase)
		}
	}
	if err == nil {
		tag, deleteErr := s.Store.Pool.Exec(completion, `DELETE FROM mcp_discovery_requests WHERE upstream_id=$1 AND lease_owner=$2 AND requested_at=$3`, id, owner, requested)
		if deleteErr == nil && tag.RowsAffected() == 1 {
			return
		}
		// A notification arriving during discovery must get a fresh reconciliation.
		_, _ = s.Store.Pool.Exec(completion, `UPDATE mcp_discovery_requests SET lease_owner=NULL,lease_until=NULL WHERE upstream_id=$1 AND lease_owner=$2`, id, owner)
	} else {
		_, _ = s.Store.Pool.Exec(completion, `UPDATE mcp_discovery_requests SET lease_owner=NULL,lease_until=now()+interval '5 seconds' WHERE upstream_id=$1 AND lease_owner=$2`, id, owner)
	}
}

func (s *Server) enqueueDiscovery(ctx context.Context) error {
	interval := s.DiscoveryInterval
	if interval == 0 {
		interval = 10 * time.Minute
	}
	// Only age out previously fetched catalogs. New upstreams and queued
	// list-change notifications do not wait for the fallback interval.
	_, err := s.Store.Pool.Exec(ctx, `INSERT INTO mcp_discovery_requests(upstream_id)
 SELECT u.id FROM upstreams u LEFT JOIN upstream_status status ON status.upstream_id=u.id
 WHERE u.kind='mcp' AND u.enabled AND (status.last_refresh_at IS NULL OR status.last_refresh_at<=now()-$1 * interval '1 second')
 ON CONFLICT(upstream_id) DO NOTHING`, interval.Seconds())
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
