package telemetry

import (
	"context"

	"github.com/bishoku/vmcp/core/internal/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// MCPRequest groups unrecognized wire methods under a single telemetry label.
func (r *Registry) MCPRequest(ctx context.Context, method string) (context.Context, trace.Span) {
	method = mcp.TelemetryMethod(method)
	attr := attribute.String("mcp.method.name", method)
	ctx, span := otel.Tracer("vmcp/mcp").Start(ctx, "MCP "+method, trace.WithAttributes(attr))
	if r != nil {
		r.mcpRequests.Add(ctx, 1, metric.WithAttributes(attr))
	}
	return ctx, span
}
