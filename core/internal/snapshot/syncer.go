// Package snapshot keeps the data plane's in-memory configuration in sync with Postgres.
package snapshot

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/bishoku/vmcp/core/internal/composite"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/logdiag"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
)

const notifyChannel = "vmcp_config"
const reconnectDelay = 2 * time.Second

// Syncer serves the latest good snapshot and refreshes it when the revision changes.
// Failed refreshes preserve data, but authorization fails closed when confirmation expires.
type Syncer struct {
	Pool         *pgxpool.Pool
	Box          *secrets.Box
	Log          *slog.Logger
	PollInterval time.Duration // fallback in case a NOTIFY is missed; default 5s

	// Configure before Start; no background callback may change these fields.
	MaxAuthorizationAge time.Duration // default 30s; cannot disable freshness
	CompositeReady      func(composite.Ticket) bool
	readiness           atomic.Uint64
	OnChange            func(*config.Snapshot)
	// OnAuthorizationLost interrupts long-lived composite work even when
	// refresh is blocked. It must only invalidate in-memory handles.
	OnAuthorizationLost func()
	fenceMu             sync.Mutex
	expiry              *time.Timer
	fenced              bool
	now                 func() time.Time
	revision            func(context.Context) (int64, error)
	load                func(context.Context) (*config.Snapshot, error)
	current             atomic.Pointer[state]
	wake                chan struct{}
	reconnects          atomic.Int64
	refreshLog          logdiag.Dependency
	listenerLog         logdiag.Dependency
	refreshNanos        atomic.Int64
	ListenerURL         string // direct PostgreSQL URL; never transaction pooling
}

const DefaultMaxAuthorizationAge = 30 * time.Second

var ErrAuthorizationStale = errors.New("authorization snapshot is stale or unavailable")

type state struct {
	readiness        uint64
	snapshot         *config.Snapshot
	confirmedAt      time.Time
	observedRevision int64
	refreshError     string
}

// Status exposes authorization freshness without configuration or secret data.
type Status struct {
	Ready            bool          `json:"ready"`
	Revision         int64         `json:"revision"`
	ObservedRevision int64         `json:"observedRevision"`
	ConfirmedAt      time.Time     `json:"confirmedAt"`
	Age              time.Duration `json:"ageNs"`
	MaxAge           time.Duration `json:"maxAgeNs"`
	Reason           string        `json:"reason"`
}

func (s *Syncer) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}
func (s *Syncer) maxAge() time.Duration {
	if s.MaxAuthorizationAge > 0 {
		return s.MaxAuthorizationAge
	}
	return DefaultMaxAuthorizationAge
}

// Snapshot is for configuration inspection/background work, never authorization admission.
func (s *Syncer) Snapshot() *config.Snapshot {
	st := s.current.Load()
	if st == nil {
		return nil
	}
	return st.snapshot
}

// AuthorizedSnapshot checks the snapshot and its confirmation in a single atomic read.
func (s *Syncer) AuthorizedSnapshot() (*config.Snapshot, error) {
	st := s.current.Load()
	if st == nil || s.clock().Sub(st.confirmedAt) >= s.maxAge() {
		return nil, ErrAuthorizationStale
	}
	return st.snapshot, nil
}

// CompositeSnapshot checks both freshness and the observed revision in
// one atomic read. A newer revision can change any REST dependency. Pause
// dispatch while loading it, but retain pools until eligibility is known.
func (s *Syncer) CompositeSnapshot() *config.Snapshot {
	st := s.current.Load()
	if st == nil || st.observedRevision > st.snapshot.Revision || s.clock().Sub(st.confirmedAt) >= s.maxAge() {
		return nil
	}
	return st.snapshot
}

func (s *Syncer) Ready() bool { _, err := s.AuthorizedSnapshot(); return err == nil }
func (s *Syncer) Status() Status {
	status := Status{MaxAge: s.maxAge(), Reason: "snapshot not loaded"}
	if st := s.current.Load(); st != nil {
		status.Revision = st.snapshot.Revision
		status.ObservedRevision = st.observedRevision
		status.ConfirmedAt = st.confirmedAt
		status.Age = s.clock().Sub(st.confirmedAt)
		status.Ready = status.Age < status.MaxAge
		status.Reason = "fresh"
		if st.refreshError != "" {
			status.Reason = "refresh failed; serving within freshness window"
		}
		if !status.Ready {
			status.Reason = "authorization snapshot confirmation expired"
		}
	}
	return status
}

// Start performs the initial load, then keeps refreshing until ctx is done.
// It returns an error only if the initial load fails.
func (s *Syncer) Start(ctx context.Context) error {
	if s.PollInterval <= 0 {
		s.PollInterval = 5 * time.Second
	}
	// Poll often enough to confirm even when the configured freshness window is short.
	s.PollInterval = min(s.PollInterval, max(time.Nanosecond, s.maxAge()/3))
	s.wake = make(chan struct{}, 1)

	if s.MaxAuthorizationAge < 0 {
		return errors.New("MaxAuthorizationAge must be positive")
	}
	started := s.clock()
	generation := s.readiness.Load()
	snap, err := store.LoadSnapshotForRuntime(ctx, s.Pool, s.Box, nil, s.CompositeReady)
	if err != nil {
		return err
	}
	if !s.confirm(ctx, &state{readiness: generation, snapshot: snap, confirmedAt: started, observedRevision: snap.Revision}) {
		return ErrAuthorizationStale
	}
	s.Log.Info("snapshot loaded", "revision", snap.Revision,
		"upstreams", len(snap.Upstreams), "virtual_servers", len(snap.VirtualServers))

	if s.OnChange != nil {
		s.OnChange(snap)
	}
	go func() { defer lifecycle.Guard(ctx, "snapshot listener"); s.listen(ctx) }()
	go func() { defer lifecycle.Guard(ctx, "snapshot refresh"); s.loop(ctx) }()
	return nil
}

// CompositeReadinessChanged requests a rebuild even when the database revision
// is unchanged. Call after changing the local set of acknowledged tickets.
func (s *Syncer) CompositeReadinessChanged() {
	s.readiness.Add(1)
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Only the refresh loop publishes confirmations. The independent timer can
// interrupt a blocked database read. Both paths check the same deadline under
// fenceMu so a late timer cannot revoke a newly confirmed generation.
func (s *Syncer) invalidateLocked() {
	if s.fenced {
		return
	}
	s.fenced = true
	s.OnAuthorizationLost()
}

func (s *Syncer) expire() {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	if st := s.current.Load(); st != nil && s.clock().Sub(st.confirmedAt) >= s.maxAge() {
		s.invalidateLocked()
	}
}

func (s *Syncer) confirm(ctx context.Context, next *state) (ok bool) {
	// Emit recovery after releasing the authorization fence.
	defer func() {
		if ok {
			s.refreshLog.Observe(ctx, s.Log, slog.LevelWarn, "snapshot refresh", nil)
		}
	}()
	if s.OnAuthorizationLost == nil {
		s.current.Store(next)
		return true
	}
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	now := s.clock()
	if prev := s.current.Load(); prev != nil && now.Sub(prev.confirmedAt) >= s.maxAge() {
		s.invalidateLocked()
	}
	remaining := s.maxAge() - now.Sub(next.confirmedAt)
	if remaining <= 0 {
		s.invalidateLocked()
		if s.current.Load() == nil {
			// Preserve the initial snapshot for inspection and let polling
			// recover a slow startup. Its original timestamp denies admission.
			s.current.Store(next)
			return true
		}
		return false
	}
	if s.fenced && len(next.snapshot.Publications.Active) > 0 {
		// The load may have raced expiry and captured the retired handles as
		// ready. Rebuild once with those handles withdrawn before serving again.
		s.CompositeReadinessChanged()
		return false
	}
	s.current.Store(next)
	s.fenced = false
	if s.expiry == nil {
		s.expiry = time.AfterFunc(remaining, func() { defer lifecycle.Guard(ctx, "snapshot expiry"); s.expire() })
	} else {
		s.expiry.Reset(remaining)
	}
	return true
}

func (s *Syncer) stopExpiry() {
	s.fenceMu.Lock()
	defer s.fenceMu.Unlock()
	if s.expiry != nil {
		s.expiry.Stop()
	}
}

func (s *Syncer) loop(ctx context.Context) {
	defer s.stopExpiry()
	t := time.NewTicker(s.PollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		s.refresh(ctx)
	}
}

func (s *Syncer) refresh(parent context.Context) {
	// Bound pool acquisition/query/decryption work as well as authorization age.
	ctx, cancel := context.WithTimeout(parent, min(s.maxAge(), 5*time.Second))
	defer cancel()
	started := s.clock()
	defer func() { s.refreshNanos.Store(s.clock().Sub(started).Nanoseconds()) }()
	revision := s.revision
	if revision == nil {
		revision = func(ctx context.Context) (int64, error) { return store.Revision(ctx, s.Pool) }
	}
	rev, err := revision(ctx)
	cur := s.current.Load()
	fail := func(observed int64, err error) {
		if cur != nil {
			copy := *cur
			copy.observedRevision = observed
			copy.refreshError = err.Error()
			s.current.Store(&copy)
			if observed > cur.snapshot.Revision && s.OnAuthorizationLost != nil {
				s.fenceMu.Lock()
				s.invalidateLocked()
				s.fenceMu.Unlock()
			}
		}
		if parent.Err() == nil {
			s.refreshLog.Observe(ctx, s.Log, slog.LevelWarn, "snapshot refresh", err, "observed_revision", observed, "max_stale_ms", s.maxAge().Milliseconds())
		}
	}
	if err != nil {
		if cur != nil {
			fail(cur.observedRevision, err)
		}
		return
	}
	if cur != nil && rev < cur.observedRevision {
		fail(cur.observedRevision, errors.New("configuration revision moved backwards"))
		return
	}
	generation := s.readiness.Load()
	if cur != nil && cur.snapshot.Revision == rev && cur.readiness == generation {
		s.confirm(ctx, &state{readiness: generation, snapshot: cur.snapshot, confirmedAt: started, observedRevision: rev})
		return
	}
	// Local readiness can only narrow or restore already authorized plans.
	// Keep the authoritative revision read above, its start time and expiry fence.
	if cur != nil && cur.snapshot.Revision == rev {
		if next := cur.snapshot.WithReadiness(s.CompositeReady); next != nil {
			if s.confirm(ctx, &state{readiness: generation, snapshot: next, confirmedAt: started, observedRevision: rev}) && s.OnChange != nil {
				s.OnChange(next)
			}
			return
		}
	}
	if cur != nil && rev < cur.snapshot.Revision {
		fail(rev, errors.New("configuration revision moved backwards"))
		return
	}
	if cur != nil && rev > cur.observedRevision {
		observed := *cur
		observed.observedRevision = rev
		s.current.Store(&observed)
	}
	load := s.load
	if load == nil {
		load = func(ctx context.Context) (*config.Snapshot, error) {
			var previous *config.Snapshot
			if cur != nil {
				previous = cur.snapshot
			}
			return store.LoadSnapshotForRuntime(ctx, s.Pool, s.Box, previous, s.CompositeReady)
		}
	}
	ctx, span := otel.Tracer("vmcp/snapshot").Start(ctx, "load configuration snapshot")
	defer span.End()
	span.SetAttributes(attribute.Int64("vmcp.observed_revision", rev))
	snap, err := load(ctx)
	if err != nil {
		span.SetStatus(codes.Error, "snapshot load failed")
		fail(rev, err)
		return
	}
	if snap.Revision < rev {
		span.SetStatus(codes.Error, "stale snapshot")
		fail(rev, errors.New("loaded snapshot precedes observed revision"))
		return
	}
	if !s.confirm(ctx, &state{readiness: generation, snapshot: snap, confirmedAt: started, observedRevision: snap.Revision}) {
		return
	}
	if s.OnChange != nil {
		s.OnChange(snap)
	}
	s.Log.InfoContext(ctx, "snapshot updated", "revision", snap.Revision, "upstreams", len(snap.Upstreams), "virtual_servers", len(snap.VirtualServers))
}

// listen wakes the refresh loop on NOTIFY, reconnecting on failure.
func (s *Syncer) listen(ctx context.Context) {
	for ctx.Err() == nil {
		started := time.Now()
		stage, err := s.listenOnce(ctx)
		if err != nil && ctx.Err() == nil {
			s.reconnects.Add(1)
			s.listenerLog.Observe(ctx, s.Log, slog.LevelWarn, "PostgreSQL configuration listener", err,
				"stage", stage, "channel", notifyChannel, "fallback", "polling",
				"poll_interval_ms", s.PollInterval.Milliseconds(), "retry_in_ms", reconnectDelay.Milliseconds(),
				"attempt_ms", time.Since(started).Milliseconds())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(reconnectDelay):
		}
	}
}

func (s *Syncer) listenOnce(ctx context.Context) (string, error) {
	url := s.ListenerURL
	if url == "" {
		url = s.Pool.Config().ConnConfig.ConnString()
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return "parse_config", err
	}
	cfg.ConnectTimeout = 5 * time.Second
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return "connect", err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()

	if _, err := conn.Exec(ctx, "LISTEN "+notifyChannel); err != nil {
		return "listen", err
	}
	s.listenerLog.Observe(ctx, s.Log, slog.LevelWarn, "PostgreSQL configuration listener", nil)
	// Catch changes that happened while we were not listening.
	s.trigger()
	for {
		if _, err := conn.WaitForNotification(ctx); err != nil {
			return "wait_for_notification", err
		}
		s.trigger()
	}
}

func (s *Syncer) trigger() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Syncer) ListenerReconnects() int64      { return s.reconnects.Load() }
func (s *Syncer) RefreshDuration() time.Duration { return time.Duration(s.refreshNanos.Load()) }
