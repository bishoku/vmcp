package virtual

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/delivery"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/upstream"
	"sync"
	"time"
)

// RunSubscriptions uses shared leases. Each replica has 32 workers, with
// a cluster-wide admission cap of 32 subscriptions and 16 per session.
func (h *Handler) RunSubscriptions(ctx context.Context) {
	if h.Delivery == nil {
		return
	}
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		dispatchSubscriptions(ctx, tick.C, subscriptionPoller(h.Snap, h.claimSubscription))
	}()
}

// Only the dispatcher calls this closure. Recheck capabilities when the
// immutable snapshot changes. Active workers still revalidate independently.
func subscriptionPoller(provider SnapshotProvider, claim func(context.Context) func()) func(context.Context) func() {
	var last *config.Snapshot
	var enabled bool
	return func(ctx context.Context) func() {
		snap := provider.Snapshot()
		if snap != last {
			last, enabled = snap, false
			if snap != nil {
				for _, v := range snap.VirtualServers {
					if resources := v.CatalogCapabilities().Resources; resources != nil && resources.Subscribe {
						enabled = true
						break
					}
				}
			}
		}
		if !enabled {
			return nil
		}
		return claim(ctx)
	}
}

// One dispatcher per replica searches for available work. Workers keep their own
// authorization checks and lease heartbeats. Empty replicas issue one claim per
// tick instead of one claim per idle worker.
func dispatchSubscriptions(ctx context.Context, ticks <-chan time.Time, claim func(context.Context) func()) {
	const capacity = 32
	completed := make(chan struct{}, capacity)
	active := 0
	fill := func() {
		for active < capacity && ctx.Err() == nil {
			work := claim(ctx)
			if work == nil {
				return
			}
			active++
			go func() {
				defer func() { completed <- struct{}{} }()
				work()
			}()
		}
	}
	fill()
	for {
		select {
		case <-ctx.Done():
			return
		case <-completed:
			active--
		case <-ticks:
			// Retry on the bounded tick, not immediately after a worker exits:
			// an upstream outage must not create a claim/release busy loop.
			fill()
		}
	}
}

func (h *Handler) subscription(ctx context.Context, sess *Session, object config.VirtualCatalogObject, exposed, original string, revision int64, subscribe bool) error {
	if h.Delivery == nil || !object.Subscribe {
		return errors.New("resource subscriptions unavailable")
	}
	if !subscribe {
		_, err := h.Delivery.Pool.Exec(ctx, `DELETE FROM mcp_resource_subscriptions WHERE session_id=$1 AND uri=$2`, sess.id, exposed)
		return err
	}
	tx, err := h.Delivery.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(19840924)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM mcp_resource_subscriptions WHERE expires_at<now()`); err != nil {
		return err
	}
	var all, own int
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE session_id=$1),COALESCE(bool_or(session_id=$1 AND uri=$2),false) FROM mcp_resource_subscriptions`, sess.id, exposed).Scan(&all, &own, &exists); err != nil {
		return err
	}
	if !exists && (all >= 32 || own >= 16) {
		return delivery.ErrCapacity
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mcp_resource_subscriptions(session_id,uri,upstream_id,original_uri,revision) VALUES($1,$2,$3,$4,$5) ON CONFLICT(session_id,uri) DO UPDATE SET expires_at=now()+interval '15 minutes',failed=false`, sess.id, exposed, object.UpstreamID, original, revision); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	wake, unsubscribe := h.Delivery.Subscribe(sess.id)
	defer unsubscribe()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		var ready, failed bool
		if err := h.Delivery.Pool.QueryRow(wait, `SELECT ready,failed FROM mcp_resource_subscriptions WHERE session_id=$1 AND uri=$2`, sess.id, exposed).Scan(&ready, &failed); err != nil {
			return err
		}
		if failed {
			return errors.New("physical subscription failed")
		}
		if ready {
			return nil
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-wake:
		case <-tick.C:
		}
	}
}
func (h *Handler) claimSubscription(parent context.Context) func() {
	if parent.Err() != nil {
		return nil
	}
	owner := delivery.UUID()
	var sid, uri, upID, original string
	claim, cancel := context.WithTimeout(parent, time.Second)
	err := h.Delivery.Pool.QueryRow(claim, `UPDATE mcp_resource_subscriptions s SET owner=$1,lease_until=now()+interval '15 seconds',ready=false FROM (SELECT session_id,uri FROM mcp_resource_subscriptions WHERE expires_at>now() AND NOT failed AND (lease_until IS NULL OR lease_until<now()) ORDER BY session_id,uri LIMIT 1 FOR UPDATE SKIP LOCKED) q WHERE s.session_id=q.session_id AND s.uri=q.uri RETURNING s.session_id,s.uri,s.upstream_id::text,s.original_uri`, owner).Scan(&sid, &uri, &upID, &original)
	cancel()
	if err != nil {
		if parent.Err() != nil {
			bounded, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = h.Delivery.Pool.Exec(bounded, `UPDATE mcp_resource_subscriptions SET owner=NULL,lease_until=NULL,ready=false WHERE owner=$1`, owner)
			cleanupCancel()
		}
		return nil
	}
	return func() { h.runClaimedSubscription(parent, owner, sid, uri, upID, original) }
}

func (h *Handler) runClaimedSubscription(parent context.Context, owner, sid, uri, upID, original string) {
	ctx, stop := context.WithTimeout(parent, 15*time.Minute)
	defer stop()
	var stopHeartbeat func()
	release := func(failed bool) {
		if stopHeartbeat != nil {
			stopHeartbeat()
		}
		if ctx.Err() != nil || parent.Err() != nil {
			failed = false
		}
		bounded, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = h.Delivery.Pool.Exec(bounded, `UPDATE mcp_resource_subscriptions SET owner=NULL,lease_until=NULL,ready=false,failed=$4 WHERE session_id=$1 AND uri=$2 AND owner=$3`, sid, uri, owner, failed)
		h.Delivery.NotifyLocal(sid)
	}
	snap, err := h.Snap.AuthorizedSnapshot()
	if err != nil {
		release(false)
		return
	}
	sess, err := h.Sessions.Resolve(ctx, sid)
	if err != nil {
		release(false)
		return
	}
	if sess == nil {
		release(true)
		return
	}
	vs, ok := snap.VirtualServers[sess.slug]
	object, mapped, allowed := catalogRoute(vs, "resource", uri, true)
	up, found := snap.Upstreams[upID]
	if !ok || !allowed || !found || !object.Subscribe || !subscriptionOwnerAllowed(sess.owner, vs, snap) || object.UpstreamID != upID || mapped != original {
		release(true)
		return
	}
	// Renew during initialization too: a slow handshake cannot outlive its fence.
	initCtx, stopInitHeartbeat := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-initCtx.Done():
				return
			case <-tick.C:
				bounded, cancel := context.WithTimeout(ctx, time.Second)
				// During the short handshake keep the original one-second renewal.
				tag, err := h.Delivery.Pool.Exec(bounded, `UPDATE mcp_resource_subscriptions SET lease_until=now()+interval '15 seconds' WHERE session_id=$1 AND uri=$2 AND owner=$3 AND lease_until>now() AND expires_at>now() AND NOT failed`, sid, uri, owner)
				cancel()
				if err != nil || tag.RowsAffected() != 1 {
					stop()
					return
				}
			}
		}
	}()
	var heartbeatOnce sync.Once
	stopHeartbeat = func() {
		heartbeatOnce.Do(func() {
			stopInitHeartbeat()
			<-heartbeatDone
		})
	}
	defer func() { stop(); stopHeartbeat() }()
	// Physical reconnects are maintenance; the user's resources/subscribe call
	// is audited by the normal virtual request handler.
	outcome, reason := "error", "activation_failed"
	defer func() {
		if ctx.Err() != nil {
			outcome, reason = "cancelled", "worker_stopped"
		}
		h.Metrics.Background("subscription", outcome)
		if h.Log != nil {
			if outcome == "error" {
				h.Log.WarnContext(ctx, "background subscription ended", "upstream", up.Slug, "virtual_server", sess.slug, "outcome", outcome, "reason", reason)
			} else {
				h.Log.Debug("background subscription ended", "upstream", up.Slug, "virtual_server", sess.slug, "outcome", outcome, "reason", reason)
			}
		}
	}()
	c, err := upstream.OpenAuth(up.Transport, up.URL, up.Headers, up.TLS, up.OAuth)
	if err != nil {
		release(true)
		return
	}
	defer func() {
		bounded, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = upstream.Call(bounded, c, "resources/unsubscribe", map[string]string{"uri": original})
		_ = c.Close(bounded)
	}()
	upstream.SetNotificationHandler(c, func(message *mcp.Message) {
		if message.Method != "notifications/resources/updated" {
			return
		}
		var p struct {
			URI string `json:"uri"`
		}
		if json.Unmarshal(message.Params, &p) != nil || p.URI != original {
			return
		}
		bounded, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_ = h.Delivery.ResourceUpdated(bounded, sid, uri, owner)
	})
	handshakeCtx, initCancel := context.WithTimeout(ctx, 10*time.Second)
	init, err := c.Initialize(handshakeCtx)
	initCancel()
	if err != nil || init.Capabilities.Resources == nil || !init.Capabilities.Resources.Subscribe {
		release(true)
		return
	}
	watching := make(chan error, 1)
	go func() { watching <- upstream.Watch(ctx, c) }()
	callCtx, callCancel := context.WithTimeout(ctx, 10*time.Second)
	_, err = upstream.Call(callCtx, c, "resources/subscribe", map[string]string{"uri": original})
	callCancel()
	if err != nil {
		release(true)
		return
	}
	if tag, err := h.Delivery.Pool.Exec(ctx, `UPDATE mcp_resource_subscriptions SET ready=true WHERE session_id=$1 AND uri=$2 AND owner=$3 AND lease_until>now() AND expires_at>now() AND NOT failed`, sid, uri, owner); err != nil || tag.RowsAffected() != 1 {
		release(false)
		return
	}
	h.Delivery.NotifyLocal(sid)
	// Handshake is complete; the watch loop now checks the lease every second.
	stopHeartbeat()
	outcome, reason = "ok", "active"
	if h.Log != nil {
		h.Log.Debug("background subscription activated", "upstream", up.Slug, "virtual_server", sess.slug)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			release(false)
			return
		case watchErr := <-watching:
			outcome, reason = "error", "stream_interrupted"
			release(errors.Is(watchErr, upstream.ErrSubscriptionTransport))
			return
		case <-tick.C:
			bounded, cancel := context.WithTimeout(ctx, time.Second)
			live, resolveErr := h.resolveLease(bounded, subscriptionLease, sid, uri, owner)
			fresh, freshErr := h.Snap.AuthorizedSnapshot()
			if resolveErr != nil || freshErr != nil {
				outcome, reason = "error", "state_unavailable"
				if errors.Is(resolveErr, errLeaseLost) {
					reason = "lease_lost"
				}
				cancel()
				release(false)
				return
			}
			valid := live != nil
			if valid {
				v, ok := fresh.VirtualServers[live.slug]
				o, mapped, selected := catalogRoute(v, "resource", uri, true)
				current, exists := fresh.Upstreams[upID]
				valid = ok && subscriptionOwnerAllowed(live.owner, v, fresh) && selected && o.Subscribe && o.UpstreamID == upID && mapped == original && exists && current.Fingerprint() == up.Fingerprint()
			}
			if !valid {
				outcome, reason = "ok", "authorization_or_configuration_changed"
				cancel()
				release(true)
				return
			}
			cancel()
		}
	}
}

func subscriptionOwnerAllowed(owner Owner, vs config.VirtualServer, snap *config.Snapshot) bool {
	switch owner.Mode {
	case "anonymous":
		return !vs.AuthRequired
	case "agent-key":
		for _, key := range snap.AgentKeys {
			if key.ID == owner.CredentialID && key.Servers[vs.Slug] && (key.ExpiresAt == nil || time.Now().Before(*key.ExpiresAt)) {
				return true
			}
		}
	case "oauth":
		for _, binding := range snap.Bindings {
			if binding.ID == owner.CredentialID && binding.Servers[vs.Slug] {
				return true
			}
		}
	}
	return false
}
