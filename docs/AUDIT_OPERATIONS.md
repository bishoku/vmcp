# Enterprise audit operations

[Retention](#delivery-and-retention) · [Evidence](#evidence-and-governance) · [Alerts](#writer-pressure-alerts) · [Isolation](#export-isolation-and-recovery-drill)

Run independent HTTPS, Kafka or RabbitMQ workers as appropriate for your
infrastructure. See [exporter configuration and delivery contracts](AUDIT_EXPORTERS.md).
Use a distinct consumer name per transport/destination; there is no cross-check.

When investigating missing evidence, first check [capture and visibility](Audit-Log.md).
Then check [writer pressure](#writer-pressure-alerts) on the originating replica.
Only committed events are available to exporters. A healthy exporter cannot
recover unflushed relax events from a lost pod.

## Delivery and retention

Run `go run ./cmd/audit-exporter` from `core/` as a separate service, injecting
`VMCP_AUDIT_EXPORT_DATABASE_URL`, `VMCP_AUDIT_EXPORT_CONSUMER` and
`VMCP_AUDIT_EXPORT_URL`. Use PostgreSQL `sslmode=verify-full` and HTTPS with a
trusted server certificate. Gateway egress controls apply to the destination.
Provision a restricted export identity using `deploy/postgres/audit-roles.sql`;
provision its LOGIN, password/certificate and network access out of band.
The export role includes SELECT access to `vmcp_schema`, `tenant_runtime_identity` and `tenants`
for startup identity checks. Existing export roles need these grants applied;
do not replace restricted runtime identities with database-owner access.
The worker has its own two-connection pool, no request-path dependency and no
payload logging. One JSON database row is POSTed with its event UUID as the
`Idempotency-Key`. The sink must acknowledge durable acceptance with a 2xx and
deduplicate that UUID. A lost acknowledgement can produce a detectable repeat.

Register the consumer in `audit_export_state` **before enabling retention**.
Consumer state survives outages and deployments; disabling the service does not
remove its retention protection. A new consumer includes all retained events,
including records committed later with lower sequence IDs. Active consumers
protect events without a delivered receipt. Deactivating a consumer explicitly
waives that protection and must be an approved evidence-operator action.
Do not change a consumer's destination without managing its receipt history.

When no receipt is due, the exporter checks two bounded ranges in one
statement. It looks around the current delivery position for new and recently
committed events. It also inspects up to 4,096 older journal entries per pass,
with a fixed upper ID for each sweep. Each range contributes up to 250 missing
receipts. A new sweep revisits lower IDs even while writes continue. The worker
skips a second claim when it inserted nothing.

Scan positions live in the exporter process. A restart begins near the newest
events and restarts the historical sweep from the oldest retained ID. Frequent
restarts or a large backlog can delay older deliveries. Keep workers running
long enough to complete a sweep. Monitor oldest undelivered age, which includes
events without receipts. Receipt counts alone omit those events. Consumers
must tolerate out-of-order delivery, including ties on retry time.

Claims expire after 30 seconds; fenced completions prevent stale workers from
marking another worker's lease complete. Retry backoff grows from 2 seconds to
one hour. After 20 failed attempts an event enters `dead`. A dead receipt can
release metadata after twice the metadata lifetime if all other checks pass. Investigate destination/certificates/access, then an evidence
operator can reset that consumer/event to `state='pending',attempts=0,
next_attempt=now(),lease_until=NULL,lease_token=NULL`. Never reset delivered
receipts casually. Restrict delivery-state access: rewriting receipts can subvert
retention. Counts by state are logged each minute without event metadata.
Alert on dead deliveries, backlog growth, database errors and disk/WAL growth.

### Cleanup and backlog

The control plane runs one cleanup worker per replica. It tracks metadata and
payload expiry separately. **Setting `VMCP_AUDIT_RETENTION_DAYS=0` keeps event
metadata indefinitely. Expired payloads are still cleaned up.** Existing holds
and active consumer obligations continue to apply.

Each sweep fixes its cutoff using database time. It visits up to 500 chronological
entries per page, even when none can be removed. Metadata cleanup expands the
selected operations and locks at most 1,000 members. It skips the entire operation
if any member is locked, recent, protected or still has a payload. Admissions
without outcomes and operations larger than 500 records stay for review.
A standalone event can expire independently. Payload cleanup handles up to
500 bodies per page. An active payload consumer needs a delivered receipt or
a saved envelope before cleanup can release the body.

Operators can [place a legal hold](Audit-Log.md#place-a-legal-hold) using
`POST /api/v1/audit-events/{event}/legal-hold` with a JSON `reason`.
A restricted control-plane login needs INSERT on `audit_legal_holds`.
Reserve DELETE for the database administrator. A successful insert returns
201. A duplicate returns 200 without modifying the original hold.

A hold protects the event and records sharing its operation or request ID.
Each cleanup transaction takes a shared lock on `audit_legal_holds` before
reading protection state. A concurrent hold writer may wait for that page.
Apply holds before expiry. Cleanup cannot restore already deleted evidence.
For an existing restricted PostgreSQL 17 cleanup login, grant `MAINTAIN` on
`audit_legal_holds` as in [the role script](../deploy/postgres/audit-roles.sql).
The built-in worker uses the control-plane login. Verify its lock permission
as well. The retention role does not need permission to edit holds.

At the start of a sweep, an indexed expiry check lets an empty queue skip
the cleanup transaction and hold lock. When candidates exist, cleanup rechecks
eligibility under the lock. This costs one extra read per nonempty sweep.

Pages have a five-second deadline. The worker waits 50 ms between busy pages.
It revisits the oldest entries after each sweep, including previously skipped
locks. A productive sweep restarts after one second. Empty or fully protected
sweeps back off from one to fifteen minutes. Errors retry the same position
with a delay of one second to one minute. A restart safely begins at the oldest
entry. Several replicas can inspect the same page, so measure combined throughput.

### Monitor cleanup

Use the control-plane OpenTelemetry series with prefixes
`vmcp_audit_retention_metadata_` and `vmcp_audit_retention_payload_`.

| Suffix | Interpretation |
|---|---|
| `deleted_total` | Compare the deletion rate with the rate at which records expire. |
| `failures_total` | Check permissions, timeouts and database pressure when this rises. |
| `last_success_timestamp_seconds` | Last committed page, including empty pages. Allow for idle backoff and disabled metadata cleanup. |
| `sweeps_total` | Completed passes. A long pass may still be advancing. |
| `cursor_lag_seconds` | Distance from the current position to the fixed cutoff. Includes protected rows. Resets to zero between passes. |

Zero cursor lag alone cannot prove that all expired evidence was removed.
Monitor disk, WAL and vacuum alongside these signals. If incomplete-operation
gauges disappear, check `vmcp_audit_pending_sample_failures_total` and
`vmcp_audit_pending_sample_last_success_timestamp_seconds`. A failed sample
does not mean zero incomplete operations. Metric reads execute no SQL.

Indexes cover `(ts,id)` retention selection, `(operation_id,stage)` lifecycle
lookups, event UUIDs and due consumer deliveries. Evaluate `EXPLAIN (ANALYZE,
BUFFERS)` on representative volumes and record latency, buffers and WAL before
changing batching/partitioning. There is no universal production throughput or
partitioning claim; tenant workload and legal-hold distribution matter.

## Evidence and governance

Stored metadata includes verified subjects, actor IDs, issuer, client IP,
virtual server/tool/upstream names, decisions, timing, revisions and correlation
IDs. Arguments/results are excluded. This metadata can still identify people.
The privacy owner defines lawful basis, region, retention, access/deletion
procedures, litigation exceptions and notification requirements. Delete expired
browser sessions and JWT denylist entries only after their expiry; retain
incident evidence separately according to approved policy.

Assign an evidence owner for access reviews, delivery backlog, hold approval,
restore testing and incident response. Record privileged containment and receipt
changes in the organization's external change-management system. Review
application, query, export and retention identities separately. Test TLS failure
and destination authorization before onboarding each sink.

For immutable retention, deliver to an externally administered WORM/object-lock
sink and retain its acceptance receipts under a separate trust boundary. A DBA
can rewrite PostgreSQL events and receipts; the database alone is not a tamper
proof ledger. Keep externally anchored hashes/signatures where policy requires
integrity verification. This implementation does not manufacture an external
trust anchor or certify SOC 2/ISO 27001/GDPR compliance.

SOC 2 evidence owners should map admission/outcome, access control, backups,
change review and monitoring to their actual control statements. ISO 27001
owners should map access, logging, key management and incident procedures to
their risk treatment plan. GDPR owners must assess minimization, subject rights,
retention and international transfers. These are organizational acceptance gates.

Reproducible integration coverage includes sink interruption/restart, duplicate
IDs, late commits, unexported retention protection and legal-hold release. Run
with real PostgreSQL using the documented verification command. Restore evidence
must include configuration, encrypted secrets with recovery keys, audit rows,
consumer registrations, delivery receipts and legal holds before re-enabling
retention or exporters. Validate counts and replay one known pending event into
a test sink; do not send restored production evidence into an unintended sink.

Local index evidence (PostgreSQL 17, 20,000 synthetic events across 365 days):
`TestRetentionIndexPlan` selected `Index Only Scan using audit_events_retention`
for the 500-row chronological candidate scan, 504 shared buffer hits and 0.115 ms
execution on the development machine. This is a candidate-scan measurement, not
an enterprise benchmark of deletion, legal-hold joins, WAL or sink throughput.
Reproduce with `go test -race -v ./internal/audit -run TestRetentionIndexPlan`.

## Writer pressure alerts

Both planes expose process counters without querying the journal on scrape.
Check each replica and correlate with pool saturation, pending bytes and the
age of the oldest pending event. The supplied rules use five-minute increases.

* **VMCPAuditPayloadOmitted** warns that relax shed content. Inspect
  `omitted_overload` records and reduce capture volume or restore write capacity.
  A queued omission can still be lost before commit.
* **VMCPAuditLoss** signals whole events dropped. Record the affected interval
  as a possible evidence gap. Process crashes can lose queued events silently.
* **VMCPAuditAdmissionBlocked** warns that strict could not admit work. Check
  capacity, database health and write errors before increasing concurrency.
* **VMCPAuditOutcomeFailure** needs immediate reconciliation. The upstream
  may have acted. Check incomplete admissions and upstream records before
  considering any retry. Never automatically repeat the tool call.

Tune thresholds against sustained deployment traffic. Process counters reset
on restart and cannot establish completeness.

## Export isolation and recovery drill

Export uses the configured consumer's deployment permission independently
of interactive reader assignments. Enqueue and lease selection both restrict
events to the deployment tenant. Investigate any old foreign receipts
separately. The worker leaves them untouched. A payload tenant mismatch
blocks delivery and returns 404 to the interactive reader. A missing body
after capture can indicate expiry. An explicit overload omission remains
visible in the event metadata.

Disabling payload export blocks subsequent claims from sending a saved
body. Creating a new encrypted snapshot also checks the current grant and
lease. Already authorized network sends can finish. Stop workers and drain
in-flight requests when an immediate cutoff is needed. A lost acknowledgement
can cause duplicate delivery. Deduplicate by event ID at the destination.

Run the following from `core` only against a disposable local PostgreSQL
container. Point `VMCP_TEST_DATABASE_URL` at that same instance. Its local
postgres user must be able to dump and restore the generated test databases.

```sh
VMCP_TEST_PG_CONTAINER=my-test-postgres go test -race -tags auditbench -count=1 -v -run '^TestAuditLogicalRestore$' ./cmd/rotate-secrets
```

The drill pauses delivery before acknowledgement, adds a hold, appends an
event, rotates keys and simulates a lost acknowledgement. It pipes a logical
dump through memory into a second test database. After schema validation the
new key must open the retained payload. The test releases the hold, expires
the body, checks revocation, then verifies byte-identical retry, receipt
cleanup and delivery of the additional event. Keep recovery keys for older
backups. Restoring a backup can also restore old grants. Reconcile permissions
and destination settings before enabling workers.

This small deterministic drill uses an in-process receiver. Separately test
external archive reconstruction, destination deduplication and recovery
time with realistic backlog and concurrent writes.
