package audit

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bishoku/vmcp/core/internal/telemetry"
)

func TestProcessAuditMetrics(t *testing.T) {
	r := telemetry.New()
	r.SetGauges(func() map[string]float64 {
		values := map[string]float64{}
		Counters{Dropped: 1, PayloadsOmitted: 2, BlockedAdmissions: 3, FailedOutcomes: 4}.AppendTo(values)
		return values
	})
	var body string
	for range 100 {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
		body = rec.Body.String()
	}
	for _, metric := range []string{"vmcp_audit_dropped_total 1", "vmcp_audit_payloads_omitted_total 2", "vmcp_audit_strict_blocked_admissions_total 3", "vmcp_audit_strict_failed_outcomes_total 4"} {
		if !strings.Contains(body, metric+"\n") {
			t.Errorf("missing %q in %s", metric, body)
		}
	}
	data, err := r.Produce(t.Context())
	if err != nil || len(data) == 0 {
		t.Fatalf("OTLP metrics: %v", err)
	}
	for _, name := range []string{"vmcp_audit_incomplete", "vmcp_audit_oldest_incomplete_seconds", "vmcp_audit_pending_sample_"} {
		if strings.Contains(body, name) {
			t.Errorf("unexpected durable gauge %s", name)
		}
	}
}
