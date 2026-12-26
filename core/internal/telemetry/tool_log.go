package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"unicode"
)

// ToolCompletion contains only resolved configuration names and bounded codes.
// Never pass raw tool parameters, caller-supplied names or error messages.
type ToolCompletion struct {
	Server, Alias, Kind, Upstream, Operation string
	Outcome, Reason                          string
}

type toolCompletionKey struct{}

// Complete publishes an immutable snapshot. A disconnected streaming request
// can finish its HTTP handler before its tool worker returns.
func (c ToolCompletion) Complete(ctx context.Context) {
	if slot, ok := ctx.Value(toolCompletionKey{}).(*atomic.Pointer[ToolCompletion]); ok {
		slot.Store(&c)
	}
}

func logName(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s)
}

func (c ToolCompletion) log(ctx context.Context, level slog.Level, route string, code int, ms int64) {
	server, alias := logName(c.Server), logName(c.Alias)
	label := "tools/call · " + server
	attrs := []slog.Attr{slog.String("route", route), slog.Int("status", code), slog.Int64("duration_ms", ms), slog.String("mcp_method", "tools/call"), slog.String("virtual_server", server), slog.String("outcome", c.Outcome)}
	if alias != "" {
		label += " / " + alias
		attrs = append(attrs, slog.String("tool", alias))
	}
	if c.Upstream != "" {
		upstream, operation := logName(c.Upstream), logName(c.Operation)
		label += " → " + strings.ToUpper(c.Kind) + " " + upstream + " / " + operation
		attrs = append(attrs, slog.String("upstream_kind", c.Kind), slog.String("upstream", upstream), slog.String("operation", operation))
	}
	if c.Reason != "" {
		attrs = append(attrs, slog.String("reason", c.Reason))
	}
	slog.LogAttrs(ctx, level, fmt.Sprintf("%s · %s · HTTP %d · %d ms", label, c.Outcome, code, ms), attrs...)
}
