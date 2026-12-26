# MCP delivery contract

This page covers 2025-06-18 sessions. For stateless calls see [protocol versions](MCP_PROTOCOL_CONTRACT.md). Initialized tools/call requests
receive POST SSE; GET SSE carries tools/list_changed or resumes the original
POST stream using Last-Event-ID. Other requests retain JSON responses. Clients
must send the session and protocol headers on reconnect and client replies.
Implementation: core/internal/virtual/handler.go and streams.go.

## Ownership, recovery and cancellation

PostgreSQL stores operation fences, exclusive stream leases, encrypted replay
events and pending server requests. HTTP disconnect does not cancel a tool.
A client can reconnect to another replica and reply there to an upstream ping.
Client request IDs, physical upstream IDs, progress tokens and server-request
IDs are mapped separately. Explicit cancellation reaches the executing worker
through shared operation state. Active workers renew every second; leases last
15 seconds. Expired workers cannot publish or renew and are marked abandoned.
Work is never automatically reexecuted after worker loss. Clients must reconcile
ambiguous outcomes with audit evidence before retrying side-effecting tools.

PostgreSQL is the durable queue. After a successful write/commit, same-process
readers wake through a bounded local channel. Readers on another data-plane
replica poll operation events every 250 ms, including resumed operations.
Idle notification streams check replay at the next one-second authorization
check. Full pages drain immediately. Pending client replies and subscription
readiness use 50 ms polling. There is no delivery LISTEN/NOTIFY connection or per-event
PostgreSQL notification. Poll intervals are not end-to-end latency guarantees:
database/pool/scheduler delays add to them. VMCP_DB_LISTENER_URL still configures
the independent configuration/snapshot listener, which is unchanged.
Replay event IDs are opaque UUIDs and are scoped to the authenticated session
and original stream. Stream ownership excludes concurrent live delivery;
replay intentionally redelivers events after the supplied cursor.

Cancellation is best effort at the physical server: vMCP sends
notifications/cancelled with the physical request ID, but cannot undo an
upstream side effect or guarantee that an upstream honors cancellation.

## Bounds and security

Concurrency protection is local to each data-plane pod, with defaults of 1024
total, 128 per virtual server and 16 per principal. Platform operators configure
these in Settings → Runtime protection. No distributed capacity
count or admission advisory lock is taken in PostgreSQL. HTTP requests, GET streams
and detached tool workers share the local budget; disconnecting HTTP does not
release a running worker's slot. Each operation allows 32 pending server requests and
256 events, reserving one terminal event; intermediate ciphertext totals are
limited to 2MiB and all events to 12MiB per operation. Upstream frames remain
limited to 10MiB. Capacity exhaustion fails closed. GET streams also use HTTP
admission budgets. Wake channels contain one coalesced signal.

Replay expires after 15 minutes. Each data plane checks for cleanup once
a minute, independently of catalog publication. One statement can abandon
up to 1,000 expired leases, delete up to 1,000 expired streams and delete
up to 1,000 finished operations older than 15 minutes. Related rows can
also be deleted by cascade. When any limit is reached the next batch starts
after 100 ms. A partial batch or an error returns to the one-minute delay.
An expired GET stream can be replaced before physical cleanup.
Monitor PostgreSQL storage, WAL and latency under load.
Payloads use the configured AES-GCM box; use the [keyring and rotation procedure](SECURITY_OPERATIONS.md#encryption-upgrades-and-recovery)
when changing encryption keys. Event payloads do not appear in audit metadata.

Reconnects reauthenticate; live streams check identity, snapshot freshness and
authoritative session state each second. With the shared PostgreSQL store,
the same statement checks stream ownership and extends a live 15-second lease
when at most 10 seconds remain. An expired lease requires a new claim.
Operation cancellation polling and execution heartbeats retain their existing
cadence. The session reaper deletes up to 200 idle or terminated sessions per
commit and rechecks concurrent touches when acquiring the row lock. Session termination closes a healthy
stream within about one second plus query scheduling. Key/policy revocation
also depends on the existing snapshot freshness bound (30 seconds).
Progress and client responses pass through PII masking; durable metadata audit
writes precede forwarding. Unsupported client features return MethodNotFound;
sampling, roots and elicitation require explicit permissions and client negotiation;
see [Client features](MCP_CLIENT_FEATURES.md).

## Discovery and shutdown

Tool-list notifications seen on active physical POST/legacy SSE connections
enqueue reconciliation. Each control-plane replica checks for work once a
second when it has capacity. A single statement leases up to two jobs and
reads their configuration revision. Publication rechecks the revision. A
notification arriving during discovery remains queued for another pass.
Every 30 seconds the control plane queues enabled MCP upstreams with no
refresh timestamp or a catalog at least `VMCP_MCP_DISCOVERY_INTERVAL` old
(default `10m`). Manual refresh and list-change notifications bypass this
age check. Allow for the next scheduler tick and worker queue time.
The gateway does not open idle upstream GET streams, so unsolicited physical
changes while idle rely on polling. This latency must not be described as
instant upstream push synchronization.

Each gateway compares the ordered, masked lists when it publishes a snapshot.
A change to resources or templates invalidates the resource list. Removing the
last entry also triggers a hint. An unrelated revision with identical lists
does not trigger one. The decision is independent of audit retention and
asynchronous audit delivery.

A new notification stream receives an initial refresh for supported lists.
Each replica can signal convergence, including local WASM readiness changes
at the same revision. A restarting replica conservatively refreshes all three
families on existing streams because it lacks their previous view. Clients
should tolerate duplicate hints and refetch the affected list from its first
page. Changes within a maintenance interval can coalesce. Treat these events
as cache invalidations. Recheck discovery after reconnecting.

The publisher writes encrypted replay and audit together in groups of up to
100 streams. It advances after commit, retains the newest 256 events per stream
and wakes local readers. Uncommitted work is local to the replica. A restart
rebuilds the refresh request from the current snapshot.

GET streams reconnect after 65 seconds; POST streams allow 75 seconds and
workers allow 70 seconds including initialization and audit work. Shutdown
stops admission, drains HTTP and workers, then cancels workers with an additional
10-second completion allowance. Compose grants 105 seconds. Retained events
survive replica restart; terminating a worker can still leave an ambiguous
physical side effect and incomplete durable audit admission.

Regression coverage: core/internal/virtual/streams_test.go exercises two-node
disconnect/replay/replies, mapped cancellation and session termination;
core/internal/delivery/store_test.go checks fencing, encrypted replay, isolation,
ownership, queue pressure and expiry. The catalog tests cover coalescing,
rollback and publication budgets. The two-pod test covers cross-replica hints.
