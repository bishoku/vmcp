package audit

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bishoku/vmcp/core/internal/telemetry"
)

func TestMetricReadersNeverRefreshPending(t *testing.T) {
	var queries atomic.Int64
	cache, stop := samplePendingMetrics(t.Context(), func(context.Context) (PendingStatus, error) {
		queries.Add(1)
		return PendingStatus{Incomplete: 7}, nil
	})
	defer stop()
	deadline := time.Now().Add(time.Second)
	for cache.latest.Load() == nil {
		if time.Now().After(deadline) {
			t.Fatal("initial refresh timed out")
		}
		time.Sleep(time.Millisecond)
	}
	r := telemetry.New()
	r.SetGauges(func() map[string]float64 {
		values := map[string]float64{}
		cache.AppendTo(values)
		Counters{Dropped: 1, PayloadsOmitted: 2, BlockedAdmissions: 3, FailedOutcomes: 4}.AppendTo(values)
		return values
	})
	var body string
	for range 100 {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		body = rec.Body.String()
	}
	for _, metric := range []string{"vmcp_audit_dropped_total 1", "vmcp_audit_payloads_omitted_total 2", "vmcp_audit_strict_blocked_admissions_total 3", "vmcp_audit_strict_failed_outcomes_total 4", "vmcp_audit_incomplete 7"} {
		if !strings.Contains(body, metric+"\n") {
			t.Errorf("missing %q in %s", metric, body)
		}
	}
	data, err := r.Produce(t.Context())
	if err != nil || len(data) == 0 || queries.Load() != 1 {
		t.Fatalf("queries=%d, err=%v", queries.Load(), err)
	}
}
