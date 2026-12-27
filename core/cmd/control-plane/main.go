package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/controlplane"
	"github.com/bishoku/vmcp/core/internal/lifecycle"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/oidc"
	"github.com/bishoku/vmcp/core/internal/secrets"
	"github.com/bishoku/vmcp/core/internal/store"
	"github.com/bishoku/vmcp/core/internal/telemetry"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Release builds set gatewayVersion to the Git tag via -ldflags.
var gatewayVersion = "dev"

func main() {
	os.Exit(telemetry.Run("control-plane", gatewayVersion, run))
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
	defer stop()
	ctx, cancelBg := context.WithCancel(context.Background())
	defer cancelBg()
	gate := &lifecycle.Gate{}
	supervisor := lifecycle.NewSupervisor(log, gate.Stop)
	gate.Supervisor = supervisor
	ctx = lifecycle.WithSupervisor(ctx, supervisor)

	mode, err := audit.DeploymentMode(os.Getenv("VMCP_AUDIT_MODE"))
	if err != nil {
		return telemetry.StartupConfig(errors.New("invalid VMCP_AUDIT_MODE"))
	}
	dbURL, err := config.MustEnv("VMCP_DATABASE_URL")
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	masterKey, err := config.MustEnv("VMCP_MASTER_KEY")
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	adminToken, err := config.MustEnv("VMCP_ADMIN_TOKEN")
	if err != nil {
		return telemetry.StartupConfig(err)
	}
	box, err := secrets.FromEnv(masterKey)
	if err != nil {
		return telemetry.StartupConfig(err)
	}

	if err := func() error {
		if config.Env("VMCP_SKIP_MIGRATIONS", "false") == "true" {
			return nil
		}
		return store.Migrate(ctx, dbURL)
	}(); err != nil {
		return telemetry.Startup("database_migration", err, "")
	}
	pool, err := store.Connect(ctx, dbURL)
	if err != nil {
		return telemetry.Startup("database_connection", err, "")
	}
	var bgWg sync.WaitGroup
	defer func() {
		cancelBg()
		bgWg.Wait()
		pool.Close()
	}()
	if err := store.CheckSchema(ctx, pool); err != nil {
		return telemetry.Startup("schema_check", err, "")
	}

	var retention audit.Retention
	if days, err := strconv.Atoi(config.Env("VMCP_AUDIT_RETENTION_DAYS", "90")); err != nil || days < 0 {
		return telemetry.StartupConfig(errors.New("VMCP_AUDIT_RETENTION_DAYS must be a non-negative integer"))
	} else {
		bgWg.Add(1)
		go func(d int) {
			defer lifecycle.Guard(ctx, "audit retention")
			defer bgWg.Done()
			retention.Run(ctx, log, pool, time.Duration(d)*24*time.Hour)
		}(days)
	}

	provider, err := oidcFromEnv(ctx, masterKey, pool)
	if err != nil {
		return telemetry.Startup("oidc_setup", err, config.Env("VMCP_OIDC_DISCOVERY_URL", os.Getenv("VMCP_OIDC_ISSUER")))
	}
	trusted, err := config.ParsePrefixes(config.Env("VMCP_TRUSTED_PROXIES", ""))
	if err != nil {
		return telemetry.Startup("VMCP_TRUSTED_PROXIES", err, "")
	}
	managed, err := strconv.ParseBool(config.Env("VMCP_MANAGED_CERTIFICATES_ENABLED", "false"))
	if err != nil {
		return telemetry.StartupConfig(errors.New("VMCP_MANAGED_CERTIFICATES_ENABLED must be a boolean"))
	}
	changes, err := strconv.ParseBool(config.Env("VMCP_CHANGE_MANAGEMENT_ENABLED", "false"))
	if err != nil {
		return telemetry.StartupConfig(errors.New("VMCP_CHANGE_MANAGEMENT_ENABLED must be a boolean"))
	}
	var discoveryInterval time.Duration
	if raw := os.Getenv("VMCP_MCP_DISCOVERY_INTERVAL"); raw != "" {
		discoveryInterval, err = time.ParseDuration(raw)
		if err != nil || discoveryInterval <= 0 {
			return telemetry.StartupConfig(errors.New("VMCP_MCP_DISCOVERY_INTERVAL must be a positive duration"))
		}
	}
	api := &controlplane.Server{ManagementMCP: os.Getenv("VMCP_MANAGEMENT_MCP_ENABLED") == "true", ManagedCertificates: managed,
		DiscoveryInterval: discoveryInterval,
		AuditMode:         mode,
		OIDC:              provider,
		Store:             &store.Store{ChangeManagement: changes, Pool: pool, Box: box, WireMockURL: strings.TrimSuffix(os.Getenv("VMCP_WIREMOCK_URL"), "/")},
		AdminToken:        adminToken,
		Version:           gatewayVersion,
		Log:               log,
		TrustedProxies:    trusted,
	}
	defer func() { cancelBg(); bgWg.Wait(); api.CloseAudit() }()
	metrics := sdk.Metrics
	api.Metrics = metrics
	bgWg.Add(1)
	go func() {
		defer lifecycle.Guard(ctx, "discovery scheduler")
		defer bgWg.Done()
		api.RunDiscovery(ctx)
	}()
	bgWg.Add(1)
	go func() {
		defer lifecycle.Guard(ctx, "change scheduler")
		defer bgWg.Done()
		api.RunChanges(ctx)
	}()
	if api.Store.WireMockURL != "" {
		bgWg.Add(1)
		go func() {
			defer lifecycle.Guard(ctx, "mock upstream maintenance")
			defer bgWg.Done()
			api.RunMockUpstreams(ctx)
		}()
	}

	readAudit := api.AuditCounters()
	metrics.SetGauges(func() map[string]float64 {
		a := readAudit()
		stats := pool.Stat()
		gauges := map[string]float64{
			"pool_acquired":                 float64(stats.AcquiredConns()),
			"pool_max":                      float64(stats.MaxConns()),
			"pool_acquire_seconds_total":    stats.AcquireDuration().Seconds(),
			"pool_empty_acquires_total":     float64(stats.EmptyAcquireCount()),
			"pool_cancelled_acquires_total": float64(stats.CanceledAcquireCount()),
		}
		a.AppendTo(gauges)
		retention.AppendTo(gauges)
		return gauges
	})

	srv := &http.Server{
		Addr:              config.Env("VMCP_CP_ADDR", ":8081"),
		Handler:           gate.Handler(metrics.Handler(api.Handler())),
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      75 * time.Second,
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
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		finishCtx, finishCancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer finishCancel()
		_ = gate.Wait(finishCtx)
		return err
	}
	log.Info("stopped")
	return supervisor.Err()
}

// oidcFromEnv returns nil when VMCP_OIDC_ISSUER is unset (sign-in with tokens only).
func oidcFromEnv(ctx context.Context, masterKey string, pool *pgxpool.Pool) (*oidc.Provider, error) {
	issuer := config.Env("VMCP_OIDC_ISSUER", "")
	if issuer == "" {
		return nil, nil
	}
	providerLogout, err := strconv.ParseBool(config.Env("VMCP_OIDC_PROVIDER_LOGOUT_ENABLED", "true"))
	if err != nil {
		return nil, telemetry.StartupConfig(errors.New("VMCP_OIDC_PROVIDER_LOGOUT_ENABLED must be true or false"))
	}
	clientID, err := config.MustEnv("VMCP_OIDC_CLIENT_ID")
	if err != nil {
		return nil, telemetry.StartupConfig(err)
	}
	redirect, err := config.MustEnv("VMCP_OIDC_REDIRECT_URL")
	if err != nil {
		return nil, telemetry.StartupConfig(err)
	}
	list := func(name string) []string {
		var out []string
		for _, g := range strings.Split(config.Env(name, ""), ",") {
			if g = strings.TrimSpace(g); g != "" {
				out = append(out, g)
			}
		}
		return out
	}
	var claimTTL time.Duration
	if raw, ok := os.LookupEnv("VMCP_OIDC_CLAIM_TTL_SECONDS"); ok {
		seconds, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || seconds <= 0 {
			return nil, telemetry.StartupConfig(errors.New("VMCP_OIDC_CLAIM_TTL_SECONDS must be an integer between 1 and 2147483647"))
		}
		claimTTL = time.Duration(seconds) * time.Second
	}
	box, err := secrets.FromEnv(masterKey)
	if err != nil {
		return nil, telemetry.StartupConfig(err)
	}
	// Cookies contain only signed references; sensitive records use the keyring.
	// A separate cookie name prevents older nodes interpreting references as identities.
	key := sha256.Sum256([]byte("vmcp-session-v1:" + masterKey + ":" + store.TenantID()))
	return oidc.New(ctx, oidc.Config{
		Issuer:                issuer,
		DisableProviderLogout: !providerLogout,
		DiscoveryURL:          config.Env("VMCP_OIDC_DISCOVERY_URL", ""),
		ClientID:              clientID,
		ClientSecret:          config.Env("VMCP_OIDC_CLIENT_SECRET", ""),
		RedirectURL:           redirect,
		ClaimTTL:              claimTTL,
		GroupsClaim:           config.Env("VMCP_OIDC_GROUPS_CLAIM", "groups"),
		AdminGroups:           list("VMCP_OIDC_ADMIN_GROUPS"),
		EditorGroups:          list("VMCP_OIDC_EDITOR_GROUPS"),
		ViewerGroups:          list("VMCP_OIDC_VIEWER_GROUPS"),
		SessionKey:            key[:],
		Sessions:              oidc.PostgresSessions{Pool: pool, Box: box, Issuer: issuer},
		ClaimPaths:            func(ctx context.Context) ([]string, error) { return store.LoadOIDCClaimPaths(ctx, pool, issuer) },
		CustomLogin: func(ctx context.Context, verifiedIssuer, subject string, claims map[string]any) (bool, error) {
			if verifiedIssuer != issuer {
				return false, nil
			}
			return store.CanOIDCLogin(ctx, pool, issuer, subject, claims)
		},
		TeamLogin: (&store.Store{Pool: pool}).Reader().CheckTeamLogin,
	})
}
