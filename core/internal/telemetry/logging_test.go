package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestLoggingLevelAndTrace(t *testing.T) {
	t.Setenv("VMCP_LOG_LEVEL", "invalid")
	if _, err := NewLogger("test"); err == nil {
		t.Fatal("invalid level accepted")
	}
	t.Setenv("VMCP_LOG_LEVEL", "DEBUG")
	log, err := NewLogger("test")
	if err != nil || !log.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal(err)
	}
	var out bytes.Buffer
	h := traceHandler{Handler: slog.NewJSONHandler(&out, nil)}
	id, _ := trace.TraceIDFromHex("12345678901234567890123456789012")
	span, _ := trace.SpanIDFromHex("1234567890123456")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: id, SpanID: span}))
	slog.New(h).With("service", "test").InfoContext(ctx, "test")
	if !strings.Contains(out.String(), id.String()) {
		t.Fatal("missing trace", out.String())
	}
}

func TestLogErrorRedactsCredential(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(traceHandler{Handler: slog.NewJSONHandler(&out, nil)}).With("err", errors.New("DSN SECRET"))
	log.Error("failed", "nested", slog.GroupValue(slog.Any("error", errors.New("PAYLOAD SECRET")), slog.String("secret", "SECRET")))
	if strings.Contains(out.String(), "SECRET") || !strings.Contains(out.String(), "DSN [REDACTED]") || !strings.Contains(out.String(), "PAYLOAD [REDACTED]") {
		t.Fatal(out.String())
	}
}

func TestReadableErrors(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(traceHandler{Handler: slog.NewJSONHandler(&buf, nil)})
	log.With("Authorization", "hidden", "err", errors.New("remote peer refused request")).WithGroup("db").Warn("listener failed", "error", errors.New("unexpected EOF\npassword=hidden"), "err", "dial redis://user:hidden@db:6379/0")
	got := buf.String()
	if strings.Contains(got, "hidden") || strings.Count(got, "\n") != 1 || !strings.Contains(got, "remote peer refused request") || !strings.Contains(got, "unexpected EOF") || !strings.Contains(got, "db:6379") {
		t.Fatal(got)
	}
}
