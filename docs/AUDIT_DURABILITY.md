# Audit durability and failure handling

[Relax](#relax-mode-default) · [Strict](#postgresql-baseline-and-guarantees) · [Incomplete calls](#incomplete-operations-and-diagnostics) · [Retention](#retention-export-and-rollout)

| Question | Relax (default) | Strict |
|---|---|---|
| What must finish before protected dispatch? | Best-effort enqueue | PostgreSQL admission commit |
| What if the writer falls behind? | Bodies can be omitted first. Whole events can still be lost. | Admission can fail and stop dispatch. |
| Can a caller see failure after a provider acted? | Yes | Yes, including when outcome persistence fails |
| What does a restart recover? | Only committed evidence | Committed admissions, including those still missing an outcome |

```mermaid
sequenceDiagram
    participant G as Gateway
    participant J as Journal
    participant P as Provider
    alt Strict
        G->>J: Commit admission
        J-->>G: Acknowledge or block dispatch
    else Relax
        G-)J: Queue admission if possible
    end
    opt Dispatch allowed
        G->>P: Execute
        P-->>G: Result or error
        alt Strict
            G->>J: Commit outcome
            J-->>G: Acknowledge or report failure
        else Relax
            G-)J: Queue outcome if possible
        end
    end
```

Use [audit investigation](Audit-Log.md) to interpret missing evidence and
[operations](AUDIT_OPERATIONS.md) to monitor backlog and retention.

## PostgreSQL baseline and guarantees

Both planes default to **relax**. A stored policy takes precedence over
`VMCP_AUDIT_MODE`. Set strict explicitly on both planes or in policy when
durable admission is required. In relax mode a configuration change can
commit even if its subsequent audit enqueue or write fails.

The following guarantees apply to **strict** mode. For allowed tool calls, the gateway commits an `admission` event in PostgreSQL before opening an upstream session or dispatching the call. Admission failure returns HTTP 503 and prevents dispatch. Audit transactions explicitly set `synchronous_commit=on`; the database must itself run with durable storage, `fsync=on` and a suitable backup/failover policy. This acknowledges local PostgreSQL WAL durability, not replication quorum or immunity to storage loss.

The admission and outcome are separate facts with distinct stable event UUIDs, one operation UUID and a server-generated request UUID. `X-Request-Id` correlates the response with persisted events. The trace ID is accepted only from a syntactically valid version-00 `traceparent`; arbitrary caller request-ID text is excluded. Outcome UUIDs derive deterministically from the operation UUID so retry/recovery across recorder instances deduplicates them. Unique indexes enforce event identity and one admission/outcome per operation. Commit acknowledgement loss can cause retry, but cannot duplicate the same event UUID.

Transient connection, serialization, deadlock and availability failures retry with backoff from 25ms to 250ms, inside a five-second write budget bounded by the caller. Permanent PostgreSQL rejections, including injected disk-full/constraint errors, stop immediately. No local WAL, disk spill or broker is used. PostgreSQL-only strict mode deliberately refuses new protected operations during database failure or resource exhaustion.

Outcomes are acknowledged before a normal tool result is returned. Completion uses its own bounded context so client cancellation does not immediately erase the outcome of an admitted action. If the outcome cannot be stored, the gateway returns 503 and leaves a durable admission without an outcome. **The upstream action may already have completed. Do not blindly retry a non-idempotent tool because this response is 503.** Use the request ID and upstream records to reconcile.

The external side effect and the audit outcome cannot be atomic. A crash immediately after admission may precede dispatch; a crash after dispatch may follow a successful side effect. Both leave detectable incomplete work. Recovery surfaces the persisted admission; it never automatically replays the tool or fabricates success. Authorization guards still apply before dispatch and retries. A denial after admission receives a denied outcome when persistence is available.

Each strict writer budgets 32 MiB for queued and flushing events together.
The estimate includes bookkeeping, variable metadata and ciphertext capacity.
Driver buffers and other process allocations can exceed this budget. New
admissions and standalone events stop when accepting them would exceed
28 MiB. A new admission rejected for capacity fails immediately, avoiding a second backlog of waiting callers. Outcomes can use the full budget. The initial 4 MiB of headroom is
shared. It cannot guarantee space, a database connection or timely commit
for any particular outcome. Queueing never acknowledges persistence.

There is no local spill file. Database pool exhaustion, database disk-full and durability acknowledgement failure block admission. The PostgreSQL fault-injection test models disk-full with SQLSTATE `53100`; it does not fill a real filesystem. Backup, replication, failover and physical disk-failure exercises remain deployment responsibilities and later operational phases.

## V3 journal writes

Tenant and historical resource checks remain row triggers. A statement-level
variant reduced nested executions but showed worse strict tail latency in
local comparisons. The writer still verifies the digest on skipped IDs.

The event contains its immutable access classification, origin, tenant and
configuration revision. The inspection view `audit_access_contexts` projects
verified rows. Missing provenance remains legacy. Resource domains still pin
the original ownership epochs. Provider evidence cannot grant consumer access.
Payload ciphertext stays separate for independent expiry and rotation.

One parameterized statement appends a single event or a bounded group. Only
new event IDs returned by PostgreSQL can receive domains and payloads. The
statement trigger forces transaction-local synchronous commit even when the
session default is off. The gateway waits for implicit commit, including any
deferred errors. Inside an administrative transaction the outer commit remains
the acknowledgement boundary. Admission and outcome still commit separately.
One client statement can execute multiple database operations and triggers.

Strict groups contain at most 64 events and target 2 MiB of reserved memory.
One larger event can run alone within the queue budget. Independent virtual
and upstream admissions and outcomes retain their own acknowledgement points.

The relax writer also submits a group of up to 200 events in one statement.
It also flushes at an estimated 2 MiB per group or on the one-second timer.
The last event can cross the byte target. The queue and in-flight group share
a 32 MiB budget. Its acknowledgement remains best effort. Both writers bisect rejected groups on input,
data or constraint errors. Each successful subgroup commits independently.
One invalid event among 64 takes at most 12 additional attempts if the database
remains healthy. All attempts share one deadline. Shared failures such as
disk exhaustion stop splitting. Relax retains only unresolved events for the
next attempt. Strict reports failures to the affected callers. A full successful group uses one client statement including
implicit commit, down from 200 appends plus BEGIN, SET LOCAL and COMMIT.

Replay identity covers prepared metadata, ordered domains, ciphertext digest
and expiry at PostgreSQL timestamp precision. Only the original outcome time
is retained when completion is reconstructed. An unpinned revision request
stays unpinned in the digest. Retry the same prepared evidence. Re-encrypting
or changing expiry produces a different input. Only the original digest survives
payload expiry or rekeying. An identical replay cannot recreate content.

Conflicting IDs fail the append, including fresh peers in the same statement.
The writer may retry smaller groups as described above. Concurrent duplicates
wait on the unique index. A volatile database function checks skipped IDs using
a fresh snapshot under READ COMMITTED. Missing or unverifiable evidence fails
closed. The digest supports idempotence within retained history. It provides
no independent tamper proof against a privileged database operator.

## Data-plane contention

VMCP_DB_AUDIT_CONNS reserves zero (shared by default), one or two connections
within VMCP_DB_MAX_CONNS. The general pool must retain at least two. A separate
pool isolates acquisition from session traffic. It cannot isolate database CPU,
WAL or locks. Strict and relax can overlap during a policy change. The control
plane keeps administrative transactions on their original connection.

Divide the rate of vmcp_audit_strict_queue_wait_seconds_total by the rate of
vmcp_audit_strict_dequeued_total to estimate mean wait before batch execution.
This excludes database execution and subgroup retries. Compare
with pool acquisition time, blocked admissions, failed outcome attempts,
incomplete operations and drops. A failed attempt can still commit later.

## Administrative transactions and secret access

Routine self-permission queries (`GET /api/v1/me/permissions`,
`POST /api/v1/me/permissions/resolve` and `POST /api/v1/configuration-access`)
do not enter durable audit admission, including when read capture is enabled.
A negative answer describes a UI choice. It does not indicate an attempted
operation. Authentication failures and denied actual operations retain their
normal audit handling. Existing historical records are unchanged.

In strict mode, the control-plane `/api/v1` API uses strict audit handling for authorized mutations, connection tests, configuration export and upstream metadata reads (which internally load encrypted connection settings). It records admission before invoking the handler. Successful configuration transactions insert `mutation` audit records in the **same transaction** as the changes. A failed mutation audit insert rolls back both changes and audit rows. Agent/admin key creation, rotation, revocation and deletion, identity binding changes, tool discovery updates and GitOps apply/prune use this path.

Each affected object contributes an identifier-only target such as `upstream:billing`, `agent-key:bot` or `identity-binding:service`; repeated writes to one object within a transaction are deduplicated. Apply can produce multiple mutation events sharing the operation ID. Mutation records include the revision visible inside that transaction. Tool records carry their authorization snapshot revision; strict standalone events and control-plane admission/outcome records with no supplied revision observe the current database revision when persisted.

Strict control-plane responses are held in a bounded 8 MiB buffer until outcome acknowledgement, including newly issued secrets. A response larger than this limit fails after recording the operation error; previously committed mutations still exist and must be reconciled. Rejected authentication and general read-only API requests are not covered by administrative admission; this phase does not claim comprehensive sign-in/session-security telemetry.

Actors identify authentication mode and immutable credential ID. OAuth/SSO records include verified subject and issuer; named admin tokens use their database UUID. The bootstrap token is identified as `bootstrap`, without storing its secret. The control plane records the direct socket peer address; it does not trust forwarded client-address headers. Names, slugs, client IPs, subject identifiers, correlation metadata and configured policy reasons can be identifying data and need access control and retention.

By default, arguments, results, request bodies, authorization headers, raw upstream errors, decrypted credentials, token secrets and URL query strings are excluded from audit rows. Optional payload capture stores policy-masked content in a separate encrypted table; see [Audit log](Audit-Log.md#payload-capture-and-masking). Settings can explicitly select relax mode for both planes. Invalid requested tool names are excluded rather than copied as arbitrary audit text. Identifier fields remain administrator-controlled metadata; they must not be used to encode secrets. Existing structured operational error logs are a separate surface and need the later privacy/error-sanitization work.

## Incomplete operations and diagnostics

- `GET /api/v1/audit-events?incomplete=true` lists admissions without outcomes, including currently running operations. Existing cursor pagination and filters remain available.
- Filters also support `stage`, `operationId`, `requestId`, `actorId` and status `started`.
- `GET /api/v1/audit-status` is authenticated and reports the control-plane process counters plus the durable backlog shared by both planes.
- Data-plane `GET /audit-status` reports its process counters and the same durable incomplete count/oldest age; it returns 503 if the database query fails. This is a probe endpoint: restrict its network access like other operational probes.
- Data-plane `/readyz` retains its authorization freshness fields and adds `audit` process counters. It does not perform an additional audit database probe.

Process counters expose `blockedAdmissions`, `failedWrites`, `deadLetters`, `dropped`, `pending` and `oldestPendingAgeSeconds`. They reset on process restart. `deadLetters` counts permanent write rejections/affected failed-batch entries; it is **not** a durable dead-letter queue. Durable admissions without outcomes are the recoverable evidence for admitted strict operations. Incomplete counts survive process restart. In relax mode, `oldestPendingAgeSeconds` and `vmcp_audit_relax_oldest_pending_seconds` report the age of the earliest event timestamp still pending in this process. This includes buffered events, writes in progress and events retained for retry. The age advances to the next oldest pending event after each batch is resolved and returns to zero when the queue drains. Event timestamps can predate enqueueing, so this gauge includes time before enqueueing and cannot measure individual commit latency.

Investigate admissions older than expected execution plus outcome-write budgets. Correlate with upstream records, then record a known reconciled outcome using the operation ID through a controlled administrative procedure. There is no automatic reconciliation API in this phase. Treat unknown execution as unknown, even when a client disconnected or an error response was returned. Successful audit outcome records establish gateway operation completion, not client receipt of the response.

## Relax mode (default)

Both planes prioritize event metadata. The writer makes the decision once
under the queue lock, before the first database attempt. Queued and flushing
events count towards pressure. If a capture would exceed 16 MiB or 1024
pending events, the incoming event keeps its metadata and loses its body.
Smaller bodies (up to 4 KiB of ciphertext capacity) can resume when they fit
under both limits. Larger bodies resume once the backlog falls to at most
8 MiB and 256 events. These initial thresholds leave space below the hard
32 MiB and 4096 channel slot limits. A metadata-only event can still exceed
either limit. No accepted or retried event is rewritten. No extra SQL is needed.

The immutable state `omitted_overload` preserves the original size and
redaction count. Stored bytes are zero and no payload row exists. This does
not change authorization, request status, failure reason or strict behavior.
The omission happens after masking and encryption, so their CPU cost remains.

Monitor `vmcp_audit_payloads_omitted_total` and `vmcp_audit_dropped_total`
on both planes. The former counts events admitted to the queue without their
body. The latter counts whole events lost. A later failure can affect both.
Process status exposes payloadsOmitted and dropped. Counters reset at restart.
For persisted counts, query the journal within the desired retention window.

```sql
SELECT count(*) FROM audit_events
WHERE ts >= now() - interval '1 hour' AND payload_state = 'omitted_overload';
```

`best_effort` is an alias for `relax`. It queues up to 4096 events and holds one batch of up to 200. A failed batch is retained with the same UUIDs and retried; the flusher stops draining the bounded queue until persistence recovers. Full queues drop newly offered events and increment `dropped`. Invalid individual events isolated after a constraint or data error increment both dropped and deadLetters. Other failures can stall the queue.

Cancellation stops new submissions and gives final batches a total ten-second flush budget. If PostgreSQL remains unavailable, remaining best-effort events are counted as dropped and an explicit shutdown-incomplete log is emitted. Process crash loses queued best-effort events. This mode neither acknowledges admission before tool dispatch nor provides complete audit coverage. It must not be presented as the strict enterprise guarantee.

## Retention, export and rollout

Retention preserves an admission and its related events while it has no outcome. Once an outcome exists, the operation's events become eligible together only after the outcome and individual rows are older than the retention cutoff. This makes incomplete work visible rather than silently expiring it. Unresolved admissions can accumulate indefinitely; operators need a reconciliation and privacy policy.

The separate `audit-exporter`, `audit-exporter-kafka` and `audit-exporter-rabbitmq` deliver JSON over HTTPS, Kafka or RabbitMQ with durable consumer receipts,
retries and recoverable dead letters. Retention protects incomplete operations,
legal holds and events without delivered receipts for active consumers. Delivery
is at least once; the sink must deduplicate stable event IDs. PostgreSQL alone is
not a tamper-evident archive. See [audit operations](AUDIT_OPERATIONS.md) for sink,
retention and least-privilege limitations. No compliance certification is implied.

Install v3 in a fresh database. Before enabling updated writers on a development
cluster, update every payload reader and exporter. Readers understand both
plain JSON and the new compressed frame inside authenticated ciphertext.
Older readers cannot decode compressed frames. Key rotation preserves the
frame. Each masked JSON body of at least 4096 bytes is compressed independently
with Zstandard only if the frame is smaller. The decoded limit is 1 MiB.
payload_stored_bytes continues to measure masked JSON before compression.
Ciphertext length can reveal compressibility. Keep database access restricted
and disable capture for sensitive traffic.

Rollback removes new correlation/lifecycle fields and deletes `started` rows to restore the old status constraint. **Archive the complete audit tables and exporter checkpoints before rollback**; otherwise incomplete-operation evidence is lost. Rollback requires a coordinated maintenance window, not a transparent production downgrade.

## Regression evidence

- `core/internal/audit/durable_test.go`: admission acknowledgement, bounded retries, permanent rejection/database failure, stable outcome UUIDs, trace validation, retained failed batches, full queues and explicit shutdown loss accounting.
- `core/internal/audit/persistence_test.go`: real child-process abrupt exit after admission, restart inspection, outcome replay deduplication, and retention preserving incomplete operations and operation pairs.
- `core/internal/virtual/durable_audit_test.go`: strict success lifecycle, database outage and injected PostgreSQL disk-full block upstream initialization; failed outcome leaves an incomplete admission after dispatch; arguments never enter audit rows.
- `core/internal/controlplane/audit_test.go`: administrative admissions/outcomes, concrete mutation targets, transactional rollback on audit failure, blocked admission, privileged export, named token attribution, query validation and secret/payload exclusion.
- `core/internal/store/migrations_test.go` checks fresh installation, incompatible databases and retry safety.

The current implementation also includes shutdown/resource bounds, metrics and independent HTTPS/Kafka/RabbitMQ
SIEM delivery. Real full-disk/restore drills, scalable retention scheduling and
restricted-role deployment verification remain production acceptance work.

See [independent audit exporters](AUDIT_EXPORTERS.md) for configuration, broker
acknowledgment boundaries and consumer naming.
