# ADR 180 — Preserve strict evidence while reducing database work

Status — Phase 1 baseline on e492bec. The [v3 plan](../VMCP_V3_ARCHITECTURE.md)
proposes storage changes. This decision fixes the comparison and safety criteria.
Phase 2 requires a fresh database. The [first journal implementation](../docs/AUDIT_DURABILITY.md#v3-journal-writes) and [comparison](../benchmark/audit/JOURNAL.md) retain separate admission and outcome commits.

## Boundaries to preserve

| Boundary | Required observable behavior | Existing evidence to rerun |
|---|---|---|
| Admission | In strict mode acknowledge durable admission before protected dispatch. On exhaustion, timeout or permanent failure refuse dispatch. Never silently downgrade. | TestStrictAuditAdmissionBeforeSideEffects, TestDurableAdmissionRejectsDatabaseAndDiskFailures |
| Dispatch | Keep guards on retries. Preserve approval reservation, admission and single-use consumption ordering. Keep preparation failures distinguishable from attempted sends. | virtual handler, invocation security and TestRESTExecutionBoundaries |
| Completion | Persist before normal success, with bounded completion independent of client cancellation. An acknowledgement failure can follow a side effect. Return the protocol error and correlation ID. Reconcile missing outcomes as unknown. Never replay a tool automatically. | TestAdmissionSurvivesProcessCrash, docs/AUDIT_DURABILITY.md |
| Identity | Separate event IDs, one operation per pair, linked parent and server request ID. Retry ambiguous commits with stable IDs. Preserve standalone denials and multiple mutation facts. | TestDurableAdmissionRetryAndIdentity |
| Ownership | Capture trusted tenant and historical resource epochs atomically. Evaluate current reader permissions against recorded ownership. Provider provenance alone grants no consumer visibility. Missing evidence fails closed. Preserve legacy classification on replay. | TestProvenanceBatchAtomicityAndLegacyReplay, TestBulkProvenanceDomainFailureRollsBackEventsAndContexts |
| Content | Pin capture policy for the operation. Mask before storage. Keep encrypted payload optional, atomic with the event and independently expirable. Never attach new content on duplicate delivery. | TestPayloadAtomicPersistenceAndPinnedMode, TestPayloadIndependentExpiry, TestBulkPayloadFailureRollsBackWholeBatch |
| Administration | Commit mutation evidence in the configuration transaction. Roll back both on failure. Keep protected response and secret release behind outcome acknowledgement. Preserve existing exemptions. | [Administrative transactions](../docs/AUDIT_DURABILITY.md) |
| Delivery and deletion | Preserve per-consumer receipts, late lower IDs, retry, expired leases and recoverable dead letters. Respect holds, incomplete operations and active delivery obligations during cleanup. | TestExporterRetryRestartRetentionAndLegalHold, TestExporterFindsLateCommittedLowerIDs, TestDeadLettersAndExpiredLeasesRemainRecoverable |

These references are starting points for regression tests. A successful benchmark
alone cannot prove the failure cases. Phase 3 made relax the default. Choose strict explicitly
when dispatch and success must wait for durable evidence. PostgreSQL synchronous commit with fsync requires
durable storage. Surviving primary loss depends on replication and failover policy.

Keep [authorization freshness](../docs/AUTHORIZATION_CONSISTENCY.md) independent
of audit batching. Agent keys normally use the confirmed snapshot (default maximum
age 30 seconds). Retain authoritative session validation, expiry, periodic touch,
late revalidation and in-flight policy. Do not extend authorization while waiting
in a writer queue. Recheck at dispatch where required. Admin checks have their own
contract. A faster writer must not introduce extra per-call lookups.

## Decisions and acceptance gates

1. Start with a PostgreSQL append-only journal. Compare shared operation provenance
   with immutable references. Enforce tenant binding, uniqueness and idempotence
   in storage. Add a conflict test for identical IDs with different content.
   Repeat after payload expiry without resurrecting data. Test cross-tenant reads,
   ownership transfer, key rotation, missing provenance and mixed invalid batches.
2. Acknowledge each waiter only after its transaction commits. Bound bytes,
   batch age, connection use and queue depth. Reserve completion capacity.
   Exercise saturation, noisy tenants, cancellation, ambiguous commit, restart,
   disk failure and failover. Kill the process on both sides of each proposed
   merged boundary. Keep separate commits wherever this loses independent evidence.
3. Preserve TestToolCallSQLBudget coverage. Tighten ceilings after measurement. Compare [all profiles](../benchmark/audit/README.md)
   on identical resources with at least three alternating runs per revision.
   Require zero errors, drops and evidence mismatches at the reference load.
   Reject added warm SQL on any equivalent path. Report median and range for
   p95/p99, throughput, pool time, WAL and storage per success. Investigate
   regressions outside baseline variation before promotion. Verify server-side
   statements, triggers, commit counts and real network latency separately.
4. Before cutover, test export replay, retention, holds, concurrent late outcomes,
   read-model lag and rebuild within v3. Keep authoritative incomplete searches
   available during rebuild. Verify that a v2 database is refused unchanged.
   Rehearse separate backups, traffic reversal and reconciliation without
   discarding evidence from either installation. Require a multi-node soak and
   restore drill before release.

Open decisions include partition uniqueness, physical payload layout, batch
limits, read lag SLO and replica durability target. V2 history stays in its own
environment. See the [installation boundary](../docs/Deployment.md#v3-installation-boundary).
