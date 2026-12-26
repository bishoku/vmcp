package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bishoku/vmcp/core/internal/agentauth"
	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/delivery"
	"github.com/bishoku/vmcp/core/internal/embedded"
	"github.com/bishoku/vmcp/core/internal/health"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/oauthtoken"
	"github.com/bishoku/vmcp/core/internal/ratelimit"
	"github.com/bishoku/vmcp/core/internal/resilience"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/snapshot"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/bishoku/vmcp/core/internal/virtual"
	"github.com/bishoku/vmcp/core/internal/wasmpool"
)

const sessionIdleTTL = 30 * time.Minute

var gatewayVersion = "dev"

func main() {
	os.Exit(telemetry.Run("data-plane", gatewayVersion, run))
}

func run(sdk *telemetry.SDK) error {
	log := sdk.Log

	if _, err := netpolicy.FromEnv(); err != nil {
		return telemetry.Startup("egress_policy", err, "")
	}
	if _, err := netpolicy.Origins(); err != nil {
		return telemetry.Startup("allowed_origins", err, "")
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx, cancelBackground := context.WithCancel(context.Background())
	defer cancelBackground()
	gate := &lifecycle.Gate{}
	supervisor := lifecycle.NewSupervisor(log, gate.Stop)
	gate.Supervisor = supervisor
	ctx = lifecycle.WithSupervisor(ctx, supervisor)
	auditCtx, cancelAudit := context.WithCancel(lifecycle.WithSupervisor(context.Background(), supervisor))
	defer cancelAudit()
	defer stop()

	dbURL, err := config.MustEnv("VMCP_DATABASE_URL")
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	masterKey, err := config.MustEnv("VMCP_MASTER_KEY")
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	box, err := secrets.FromEnv(masterKey)
	if err != nil {
		return telemetry.StartupConfig(err)
	}

	pool, journal, err := store.DataPools(ctx, dbURL)
	if err != nil {
		return telemetry.Startup("database_connection", err, "")
	}
	if journal != pool {
		defer journal.Close()
	}
	if err := store.CheckSchema(ctx, pool); err != nil {
		pool.Close()
		return telemetry.Startup("schema_check", err, "")
	}
	auditMode, err := audit.DeploymentMode(config.Env("VMCP_AUDIT_MODE", ""))
	if err != nil {
		pool.Close()
		return telemetry.StartupConfig(errors.New("invalid VMCP_AUDIT_MODE"))
	}
	auditor := audit.NewRuntime(auditCtx, journal, box, log, auditMode)
	// Cancel background goroutines (the NOTIFY listener holds a pool connection)
	// and let the audit writer flush before closing the pool, otherwise Close
	// blocks on error exits and buffered events are lost.
	defer func() {
		cancelBackground()
		cancelAudit()
		<-auditor.Done()
		pool.Close()
	}()

	drainTimeout, err := time.ParseDuration(config.Env("VMCP_DRAIN_TIMEOUT", "75s"))
	if err != nil || drainTimeout < 65*time.Second || drainTimeout > 2*time.Minute {
		return telemetry.StartupConfig(errors.New("VMCP_DRAIN_TIMEOUT must be between 65s and 2m"))
	}
	maxStale, err := time.ParseDuration(config.Env("VMCP_AUTH_MAX_STALE", "30s"))
	if err != nil || maxStale <= 0 {
		return telemetry.StartupConfig(errors.New("VMCP_AUTH_MAX_STALE must be a positive duration"))
	}
	sessions := virtual.NewManager()
	defer sessions.Close()
	sessions.Store = virtual.PGSessionStore{Pool: pool}
	deliveryStore := &delivery.Store{Pool: pool, Box: box}
	syncer := &snapshot.Syncer{Pool: pool, Box: box, Log: log, MaxAuthorizationAge: maxStale, ListenerURL: config.Env("VMCP_DB_LISTENER_URL", ""),
		OnChange: func(snap *config.Snapshot) {
			auditor.SetSettings(snap.Audit)
			sessions.Reconcile(snap)
			deliveryStore.ObserveCatalog(snap)
			var configs []oauthtoken.Config
			for _, up := range snap.Upstreams {
				if up.OAuth != nil {
					configs = append(configs, *up.OAuth)
				}
			}
			oauthtoken.Retain(configs)
		},
	}
	var runtime *embedded.Manager
	memory, idle, err := compositeConfig()
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	if memory > 0 {
		budget, err := wasmpool.NewBudget(memory)
		if err != nil {
			return telemetry.Startup("composite_memory_budget", err, "")
		}
		defer budget.Close()
		runtime = embedded.Attach(syncer, budget, idle)
	}
	if err := syncer.Start(ctx); err != nil {
		return telemetry.Startup("initial_snapshot", err, "")
	}

	go func() { defer lifecycle.Guard(ctx, "session reaper"); sessions.RunReaper(ctx, sessionIdleTTL) }()

	// Consecutive failures before an upstream is cut off, and how long it stays cut off. 0 disables.
	threshold, err := strconv.Atoi(config.Env("VMCP_BREAKER_THRESHOLD", "5"))
	if err != nil || threshold < 0 {
		return telemetry.StartupConfig(errors.New("VMCP_BREAKER_THRESHOLD must be a non-negative integer"))
	}
	cooldown, err := time.ParseDuration(config.Env("VMCP_BREAKER_COOLDOWN", "30s"))
	if err != nil || cooldown <= 0 {
		return telemetry.StartupConfig(errors.New("VMCP_BREAKER_COOLDOWN must be a positive duration such as 30s"))
	}
	breakers := resilience.NewRegistry(threshold, cooldown)

	// Rate limits are per node unless Redis is configured; Redis is never required.
	var limiter ratelimit.Limiter = ratelimit.NewLocal()
	if url := config.Env("VMCP_REDIS_URL", ""); url != "" {
		if limiter, err = ratelimit.NewRedis(url, log); err != nil {
			return telemetry.Startup("VMCP_REDIS_URL", err, "")
		}
		policy := config.Env("VMCP_REDIS_FAILURE_POLICY", "local")
		if policy != "local" && policy != "strict" {
			return telemetry.StartupConfig(errors.New("VMCP_REDIS_FAILURE_POLICY must be local or strict"))
		}
		limiter.(*ratelimit.FailOpen).Strict = policy == "strict"
		log.Info("rate limits are shared through Redis", "failure_policy", policy)
	} else {
		log.Info("rate limits are counted per node (set VMCP_REDIS_URL to share them)")
	}

	interval, err := time.ParseDuration(config.Env("VMCP_HEALTH_INTERVAL", "30s"))
	if err != nil || interval < 0 {
		return telemetry.StartupConfig(errors.New("VMCP_HEALTH_INTERVAL must be a duration such as 30s (0 disables)"))
	}
	node := config.Env("VMCP_NODE_ID", "")
	if node == "" {
		node, _ = os.Hostname()
	}
	go func() {
		defer lifecycle.Guard(ctx, "upstream health")
		(&health.Checker{Pool: pool, Snap: syncer, Breakers: breakers, Node: node, Interval: interval, Log: log}).Run(ctx)
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		status := syncer.Status()
		readyCtx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		var writable bool
		if err := pool.QueryRow(readyCtx, "SELECT NOT pg_is_in_recovery() AND current_setting('transaction_read_only') = 'off'").Scan(&writable); err != nil || !writable {
			status.Ready = false
			status.Reason = "audit_database_unavailable"
		}
		if redis, ok := limiter.(*ratelimit.FailOpen); ok && redis.Strict && redis.Check(readyCtx) != nil {
			status.Ready = false
			status.Reason = "shared_quota_unavailable"
		}
		if gate.Draining() {
			status.Ready = false
			status.Reason = "draining"
		}
		w.Header().Set("Content-Type", "application/json")
		if gate.Draining() || !status.Ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(struct {
			snapshot.Status
			Audit     audit.Counters  `json:"audit"`
			Composite embedded.Status `json:"composite"`
		}{status, auditor.Stats(), embedded.Report(syncer, runtime)})
	})
	mux.HandleFunc("GET /audit-status", func(w http.ResponseWriter, r *http.Request) {
		pending, err := audit.Pending(r.Context(), pool)
		if err != nil {
			http.Error(w, "audit database unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"process": auditor.Stats(), "durable": pending})
	})
	trusted, err := config.ParsePrefixes(config.Env("VMCP_TRUSTED_PROXIES", ""))
	if err != nil {
		return telemetry.Startup("VMCP_TRUSTED_PROXIES", err, "")
	}
	var jwt *agentauth.Verifier
	var denylist *agentauth.Denylist
	var scopes []string
	if issuer := config.Env("VMCP_AGENT_OIDC_ISSUER", ""); issuer != "" {
		scopes, err = parseAgentScopes(config.Env("VMCP_AGENT_OIDC_SCOPES", ""))
		if err != nil {
			return telemetry.StartupConfig(err)
		}
		interval, err := time.ParseDuration(config.Env("VMCP_JWT_REVOCATION_REFRESH_INTERVAL", "1m"))
		if err != nil || interval <= 0 {
			return telemetry.StartupConfig(errors.New("VMCP_JWT_REVOCATION_REFRESH_INTERVAL must be a positive duration"))
		}
		denylist = new(agentauth.Denylist)
		var algs []string
		for _, a := range strings.Split(config.Env("VMCP_AGENT_OIDC_ALGS", ""), ",") {
			if a = strings.TrimSpace(a); a != "" {
				algs = append(algs, a)
			}
		}
		jwt, err = agentauth.NewVerifier(ctx, agentauth.Config{
			Issuer: issuer, DiscoveryURL: config.Env("VMCP_AGENT_OIDC_DISCOVERY_URL", ""),
			Audience: config.Env("VMCP_AGENT_OIDC_AUDIENCE", ""), Algs: algs,
			Revocations: denylist,
		})
		if err != nil {
			if errors.Is(err, agentauth.ErrAudienceRequired) || errors.Is(err, agentauth.ErrAlgorithmNotAllowed) {
				return telemetry.StartupConfig(err)
			}
			return telemetry.Startup("agent_oidc_setup", err, config.Env("VMCP_AGENT_OIDC_DISCOVERY_URL", issuer))
		}
		go func() {
			defer lifecycle.Guard(ctx, "JWT denylist refresh")
			denylist.Run(ctx, pool, interval, log)
		}()
		log.Info("accepting access tokens from an identity provider", "issuer", issuer)
	}

	go func() {
		defer lifecycle.Guard(ctx, "catalog publication")
		deliveryStore.Run(ctx)
	}()
	go func() {
		defer lifecycle.Guard(ctx, "delivery cleanup")
		deliveryStore.RunCleanup(ctx)
	}()
	if config.Env("VMCP_APPROVAL_URL", "") != "" {
		return telemetry.StartupConfig(errors.New("VMCP_APPROVAL_URL was removed; configure invocation-security policies"))
	}
	metrics := sdk.Metrics
	virtualHandler := &virtual.Handler{Metrics: metrics, ReserveInvocation: func(ctx context.Context, id, binding string) error {
		tag, err := pool.Exec(ctx, `INSERT INTO invocation_dispatches(operation_id,binding_hash) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, binding)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("operation already dispatched")
		}
		return nil
	}, Snap: syncer, Sessions: sessions, Delivery: deliveryStore, Log: log, TrustedProxies: trusted, Audit: auditor, Breakers: breakers, Limiter: limiter,
		JWT: jwt, OAuthScopes: scopes, PublicURL: config.Env("VMCP_PUBLIC_URL", "")}
	if runtime != nil {
		virtualHandler.CompositeLookup = runtime.Lookup
		run, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); defer lifecycle.Guard(run, "embedded composite runtime"); runtime.Run(run) }()
		defer func() { stop(); <-done }()
	}
	virtualHandler.RunSubscriptions(ctx)
	virtualHandler.Register(mux)
	omniSecret := config.Env("VMCP_OMNI_SECRET", "")
	if omniSecret != "" && len(omniSecret) < 32 {
		return telemetry.StartupConfig(errors.New("VMCP_OMNI_SECRET must contain at least 32 characters"))
	}
	omniAllowAnonymous, err := strconv.ParseBool(config.Env("VMCP_OMNI_ALLOW_ANONYMOUS", "false"))
	if err != nil {
		return telemetry.StartupConfig(errors.New("VMCP_OMNI_ALLOW_ANONYMOUS must be a boolean"))
	}
	virtualHandler.OmniAllowAnonymous = omniAllowAnonymous
	virtualHandler.RegisterOmni(mux, omniSecret)
	defer virtualHandler.StopWorkers()

	metrics.SetGauges(func() map[string]float64 {
		status := syncer.Status()
		stats := pool.Stat()
		a := auditor.Stats()
		gauges := map[string]float64{"streams_active": float64(virtualHandler.ActiveStreams()), "sessions_active": float64(sessions.Len()), "snapshot_age_seconds": status.Age.Seconds(), "snapshot_revision": float64(status.Revision), "snapshot_refresh_seconds": syncer.RefreshDuration().Seconds(), "listener_reconnects_total": float64(syncer.ListenerReconnects()), "pool_acquired": float64(stats.AcquiredConns()), "pool_max": float64(stats.MaxConns()), "pool_acquire_seconds_total": stats.AcquireDuration().Seconds(), "pool_empty_acquires_total": float64(stats.EmptyAcquireCount()), "pool_cancelled_acquires_total": float64(stats.CanceledAcquireCount())}
		gauges["snapshot_observed_revision"] = float64(status.ObservedRevision)
		a.AppendTo(gauges)
		cs := embedded.Report(syncer, runtime)
		gauges["composite_publications_ready"] = float64(cs.Ready)
		gauges["composite_publications_pending"] = float64(cs.Pending)
		gauges["composite_tools_invalid"] = float64(cs.Invalid)
		gauges["composite_configured"] = 0
		if cs.Configured {
			gauges["composite_configured"] = 1
		}
		for _, reason := range []string{"disabled", "snapshot", "preparing", "capacity", "artifact", "timeout", "reset", "package"} {
			gauges["composite_pending_"+reason] = float64(cs.Reasons[reason])
		}
		if journal != pool {
			js := journal.Stat()
			gauges["audit_pool_acquire_seconds_total"] = js.AcquireDuration().Seconds()
			gauges["audit_pool_max"] = float64(js.MaxConns())
			gauges["audit_pool_empty_acquires_total"] = float64(js.EmptyAcquireCount())
		}
		if denylist != nil {
			denylist.AppendTo(gauges)
		}
		if redis, ok := limiter.(*ratelimit.FailOpen); ok {
			gauges["redis_failures_total"] = float64(redis.Failures.Load())
			if redis.Degraded.Load() {
				gauges["redis_degraded"] = 1
			} else {
				gauges["redis_degraded"] = 0
			}
		}
		for name, value := range deliveryStore.AdmissionMetrics() {
			gauges[name] = value
		}
		gauges["breaker_oldest_probe_seconds"] = breakers.OldestProbeAge().Seconds()
		states := breakers.CountStates()
		gauges["breakers_open"] = float64(states[resilience.Open])
		gauges["breakers_half_open"] = float64(states[resilience.HalfOpen])
		gauges["breakers_closed"] = float64(states[resilience.Closed])
		return gauges
	})

	srv := &http.Server{
		Addr:              config.Env("VMCP_DP_ADDR", ":8080"),
		Handler:           gate.Handler(metrics.Handler(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return telemetry.Startup("http_listener", err, "")
	case <-signalCtx.Done():
	case <-supervisor.Done():
	}

	gate.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = srv.Close()
		finishCtx, finishCancel := context.WithTimeout(context.Background(), 6*time.Second)
		_ = gate.Wait(finishCtx)
		finishCancel()
	}
	if err := virtualHandler.WaitWorkers(shutdownCtx); err != nil {
		virtualHandler.StopWorkers()
		finishCtx, finishCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer finishCancel()
		_ = virtualHandler.WaitWorkers(finishCtx)
	}
	if shutdownErr != nil {
		return shutdownErr
	}

	log.Info("stopped")
	return supervisor.Err()
}

func compositeConfig() (uint64, int, error) {
	if os.Getenv("VMCP_COMPOSITE_WORKER_ADDR") != "" {
		return 0, 0, errors.New("external composite workers are no longer supported by data-plane. Remove VMCP_COMPOSITE_WORKER_ADDR and set VMCP_COMPOSITE_MEMORY_MIB to enable embedded execution")
	}
	memory, err := strconv.ParseUint(config.Env("VMCP_COMPOSITE_MEMORY_MIB", "0"), 10, 43)
	if err != nil {
		return 0, 0, errors.New("VMCP_COMPOSITE_MEMORY_MIB must be a non-negative MiB budget")
	}
	idle, err := strconv.Atoi(config.Env("VMCP_COMPOSITE_MIN_IDLE", "0"))
	if err != nil || idle < 0 || (memory == 0 && idle > 0) {
		return 0, 0, errors.New("VMCP_COMPOSITE_MIN_IDLE must be non-negative and requires a memory budget when positive")
	}
	return memory << 20, idle, nil
}

// parseAgentScopes accepts a comma-separated list of RFC 6749 scope tokens.
// Only these validated values may be interpolated into the Bearer challenge.
func parseAgentScopes(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var scopes []string
	for item := range strings.SplitSeq(raw, ",") {
		scope := strings.Trim(item, " ")
		if scope == "" {
			return nil, errors.New("VMCP_AGENT_OIDC_SCOPES contains an empty scope")
		}
		for _, c := range scope {
			if c < '!' || c > '~' || c == '"' || c == '\\' {
				return nil, errors.New("VMCP_AGENT_OIDC_SCOPES contains an invalid scope token")
			}
		}
		scopes = append(scopes, scope)
	}
	return scopes, nil
}
