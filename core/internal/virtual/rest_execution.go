package virtual

import (
	"context"
	"encoding/json"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
	"github.com/bishoku/vmcp/core/internal/restapi"
	"github.com/bishoku/vmcp/core/internal/telemetry"
)

func restIdentity(owner Owner, tenant, server string) restapi.Identity {
	return restapi.Identity{
		Type: owner.Mode, ID: owner.CredentialID,
		Issuer: owner.Issuer, Subject: owner.Subject,
		Tenant: tenant, VirtualServer: server,
	}
}

// runREST dispatches once against the already resolved snapshot target. The
// caller has prepared headers, enforced invocation policy and admitted audit.
// Consume runs inside the measured operation so encoding errors still count
// towards metrics and breaker health. The guard retains its existing session freshness checks.
func (h *Handler) runREST(ctx context.Context, up config.Upstream, name string, args json.RawMessage, identity restapi.Identity, consume func(restapi.OperationResult) error) (callErr error) {
	ctx, span := startUpstream(ctx, up, name)
	var status string
	defer func() { endUpstream(span, status, callErr) }()
	ctx = audit.WithProvider(ctx, up.Slug, up.AuditDomain)
	if err := checkAuthorization(ctx); err != nil {
		return err
	}
	// One admission per REST operation, regardless of how the tool was exposed.
	// Unlimited targets skip key construction, locking and the rate limiter.
	if up.RESTQuota != (restapi.Quota{}) {
		release, err := h.admitTarget(ctx, up.Tenant, up.ID, up.RESTQuota)
		if err != nil {
			return err
		}
		defer release()
	}
	complete, allowed := h.Breakers.Get(up.ID).Acquire()
	if !allowed {
		return errCircuitOpen
	}
	done := h.Metrics.BeginOperation(telemetry.Operation{
		Family: "upstream_requests", Upstream: up.Slug, Method: mcp.MethodToolsCall, Tool: name,
	})
	// Token acquisition can outlive authorization. Recheck immediately before HTTP.
	authorize := func() error { return checkAuthorization(ctx) }
	result, err := up.REST.ExecuteOperation(ctx, up.URL, name, args, up.Headers, up.TLS, identity, authorize)
	if err == nil {
		err = consume(result)
	}
	status = operationStatus(ctx, result.IsError(), err)
	done(status)
	complete(breakerOutcome(ctx, err))
	return err
}
