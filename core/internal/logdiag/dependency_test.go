package logdiag

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestFailureAndRecovery(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&out, nil))
	var d Dependency
	observe := func(err error) { d.Observe(t.Context(), log, slog.LevelWarn, "listener", err) }
	observe(nil)
	observe(io.EOF)
	observe(io.EOF)
	observe(context.DeadlineExceeded)
	d.last = time.Now().Add(-time.Minute)
	observe(context.DeadlineExceeded)
	observe(nil)
	observe(nil)
	got := out.String()
	if strings.Count(got, "listener failed") != 3 || strings.Count(got, "listener recovered") != 1 || !strings.Contains(got, "\"suppressed_failures\":1") || !strings.Contains(got, "connection_closed") {
		t.Fatal(got)
	}
}
