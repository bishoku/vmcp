package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/bishoku/vmcp/core/internal/logdiag"
)

type traceHandler struct {
	slog.Handler
	nativeIDs bool
}

type levelHandler struct {
	slog.Handler
	min slog.Level
}

func (h levelHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.min && h.Handler.Enabled(ctx, l)
}
func (h levelHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return levelHandler{h.Handler.WithAttrs(a), h.min}
}
func (h levelHandler) WithGroup(n string) slog.Handler {
	return levelHandler{h.Handler.WithGroup(n), h.min}
}

func (h traceHandler) Handle(ctx context.Context, record slog.Record) error {
	safe := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	span := trace.SpanContextFromContext(ctx)
	id := RequestID(ctx)
	record.Attrs(func(attr slog.Attr) bool {
		if (attr.Key == "request_id" && id != "") || (span.IsValid() && (attr.Key == "trace_id" || attr.Key == "span_id")) {
			return true
		}
		safe.AddAttrs(safeLogAttr(attr))
		return true
	})
	record = safe
	if id != "" {
		record.AddAttrs(slog.String("request_id", id))
	}
	if span.IsValid() && !h.nativeIDs {
		record.AddAttrs(slog.String("trace_id", span.TraceID().String()), slog.String("span_id", span.SpanID().String()))
	}
	return h.Handler.Handle(ctx, record)
}
func (h traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	safe := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		safe[i] = safeLogAttr(a)
	}
	return traceHandler{h.Handler.WithAttrs(safe), h.nativeIDs}
}
func (h traceHandler) WithGroup(name string) slog.Handler {
	return traceHandler{h.Handler.WithGroup(name), h.nativeIDs}
}
func NewLogger(service string) (*slog.Logger, error) {
	return newLogger(service, nil)
}
func newLogger(service string, extra slog.Handler) (*slog.Logger, error) {
	var level slog.Level
	value := strings.ToUpper(os.Getenv("VMCP_LOG_LEVEL"))
	if value == "" {
		value = "INFO"
	}
	if level.UnmarshalText([]byte(value)) != nil {
		return nil, errors.New("VMCP_LOG_LEVEL must be DEBUG, INFO, WARN or ERROR")
	}
	switch value {
	case "DEBUG", "INFO", "WARN", "ERROR":
	default:
		return nil, errors.New("VMCP_LOG_LEVEL must be DEBUG, INFO, WARN or ERROR")
	}
	var h slog.Handler = traceHandler{Handler: slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})}
	if extra != nil {
		h = slog.NewMultiHandler(h, traceHandler{levelHandler{extra, level}, true})
	}
	return slog.New(h).With("service", service), nil
}

// Unknown errors can embed DSNs, URLs or payloads. Format errors identically
// for JSON, OTLP, bound attributes and nested groups.
func safeLogAttr(attr slog.Attr) slog.Attr {
	// Drop credentials even when attached before the log call or in a group.
	switch strings.ToLower(strings.ReplaceAll(attr.Key, "-", "_")) {
	case "password", "passwd", "pwd", "token", "authorization", "proxy_authorization", "cookie", "set_cookie", "api_key", "x_api_key", "secret", "client_secret", "access_token", "refresh_token", "id_token", "dsn", "private_key", "master_key":
		return slog.String(attr.Key, "[REDACTED]")
	}
	attr.Value = attr.Value.Resolve()
	if attr.Value.Kind() == slog.KindString && (attr.Key == "err" || attr.Key == "error") {
		attr.Value = slog.StringValue(logdiag.Text(attr.Value.String()))
	}
	if attr.Value.Kind() == slog.KindAny {
		if err, ok := attr.Value.Any().(error); ok {
			attr.Value = slog.StringValue(logdiag.Error(err))
		}
	}
	if attr.Value.Kind() == slog.KindGroup {
		items := attr.Value.Group()
		safe := make([]slog.Attr, len(items))
		for i, a := range items {
			safe[i] = safeLogAttr(a)
		}
		attr.Value = slog.GroupValue(safe...)
	}
	return attr
}
