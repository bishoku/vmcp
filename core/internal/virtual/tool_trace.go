package virtual

import (
	"context"
	"errors"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/bishoku/vmcp/core/internal/config"
	"github.com/bishoku/vmcp/core/internal/mcp"
)

func upstreamKind(up config.Upstream) string {
	switch {
	case up.Kind == "local", up.Kind == "composite_rest":
		return up.Kind
	case up.REST != nil:
		return "rest"
	default:
		return "mcp"
	}
}

// Only names resolved from the active snapshot belong in span names.
func traceAlias(span trace.Span, server, alias string) {
	if span.IsRecording() {
		span.SetName("Virtual: " + server + " / " + alias)
		span.SetAttributes(attribute.String("vmcp.tool", alias))
	}
}

func traceTarget(span trace.Span, up config.Upstream, operation string) {
	span.SetAttributes(attribute.String("vmcp.upstream", up.Slug),
		attribute.String("vmcp.upstream.kind", upstreamKind(up)),
		attribute.String("vmcp.upstream.operation", operation))
}

func startUpstream(ctx context.Context, up config.Upstream, operation string) (context.Context, trace.Span) {
	ctx, span := otel.Tracer("vmcp/virtual").Start(ctx, "upstream")
	if span.IsRecording() {
		span.SetName(strings.ToUpper(upstreamKind(up)) + ": " + up.Slug + " / " + operation)
		traceTarget(span, up, operation)
	}
	return ctx, span
}

// Reasons are bounded codes. Raw errors can include arguments and upstream responses.
func traceOutcome(span trace.Span, outcome, reason string) {
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(attribute.String("vmcp.outcome", outcome))
	switch outcome {
	case "denied":
		span.AddEvent("invocation denied", trace.WithAttributes(attribute.String("vmcp.reason", reason)))
	case "tool_error", "error", "cancelled":
		if reason == "" {
			reason = outcome
		}
		span.SetAttributes(attribute.String("error.type", reason))
		span.SetStatus(codes.Error, reason)
	}
}

func endUpstream(span trace.Span, outcome string, err error) {
	defer span.End()
	if !span.IsRecording() {
		return
	}
	var rpc *mcp.Error
	var limited *targetLimitError
	switch {
	case err == nil:
		traceOutcome(span, outcome, "")
	case errors.Is(err, errCircuitOpen):
		span.AddEvent("circuit breaker open")
		traceOutcome(span, "error", "circuit_open")
	case errors.Is(err, errAuthorizationChanged):
		traceOutcome(span, "denied", "authorization_changed")
	case errors.As(err, &limited):
		traceOutcome(span, "denied", "target_limit")
	case errors.As(err, &rpc):
		traceOutcome(span, "error", "upstream_rpc_error")
	case errors.Is(err, context.DeadlineExceeded):
		traceOutcome(span, "error", "timeout")
	case errors.Is(err, context.Canceled):
		traceOutcome(span, "cancelled", "cancelled")
	default:
		traceOutcome(span, "error", "upstream_error")
	}
}
