package audit

// AppendTo exposes process counters without querying PostgreSQL.
func (a Counters) AppendTo(g map[string]float64) {
	g["audit_failed_writes_total"] = float64(a.FailedWrites)
	g["audit_dropped_total"] = float64(a.Dropped)
	g["audit_queue_pending"] = float64(a.Pending)
	g["audit_strict_queue_wait_seconds_total"] = float64(a.QueueWaitNanos) / 1e9
	g["audit_strict_dequeued_total"] = float64(a.Dequeued)
	g["audit_strict_batches_total"] = float64(a.Batches)
	g["audit_strict_failed_outcomes_total"] = float64(a.FailedOutcomes)
	g["audit_strict_blocked_admissions_total"] = float64(a.BlockedAdmissions)
	g["audit_payloads_omitted_total"] = float64(a.PayloadsOmitted)
	g["audit_pending_bytes"] = float64(a.PendingBytes)
	g["audit_relax_oldest_pending_seconds"] = float64(a.OldestPendingAgeSeconds)
}
