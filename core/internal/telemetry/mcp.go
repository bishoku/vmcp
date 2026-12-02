package telemetry

import (
	"context"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// MCPRequest groups unrecognized wire methods under a single telemetry label.
func (r *Registry) MCPRequest(ctx context.Context, method string) (context.Context, trace.Span) {
	switch method {
	case "server/discover", "initialize", "notifications/initialized", "ping", "tools/list", "tools/call", "resources/list", "resources/templates/list", "resources/read", "resources/subscribe", "resources/unsubscribe", "prompts/list", "prompts/get", "completion/complete", "logging/setLevel", "notifications/cancelled", "notifications/progress":
	case "":
		method = "response"
	default:
		method = "_OTHER"
	}
	attr := attribute.String("mcp.method.name", method)
	ctx, span := otel.Tracer("vmcp/mcp").Start(ctx, "mcp "+method, trace.WithAttributes(attr))
	if r != nil {
		r.mcpRequests.Add(ctx, 1, metric.WithAttributes(attr))
	}
	return ctx, span
}
