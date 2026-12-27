# Resilience and high availability

## Multiple data-plane nodes

Load balance replicas of the same tenant against the same PostgreSQL database.
Each replica keeps its own provider connections, circuit breakers and WASM
pools. Budget database connections and warm memory again for every replica.
Redis is optional for sharing rate counters.

| Failure or change | What the client can rely on |
|---|---|
| Session request reaches another replica | The gateway checks shared ownership. It may reopen an upstream session. Affinity is optional. |
| A session is deleted elsewhere | The next authoritative lookup sees termination. In-flight dispatch can briefly reuse a valid check. |
| A gateway loses database contact | Session checks can fail immediately. Snapshot authorization expires at `VMCP_AUTH_MAX_STALE` (default 30 s). |
| A pod disappears during a call | Other pods can serve new requests. Reconcile the interrupted action before retrying it. Relax can lose queued evidence. |
| A rollout starts | Verify each replica's composite readiness and leave room for draining pools and surge replicas. |

See [authorization windows](AUTHORIZATION_CONSISTENCY.md),
[replay limits](MCP_DELIVERY.md) and [pool retirement](composite-embedded.md).

## Circuit breaker

Per node and upstream. After `VMCP_BREAKER_THRESHOLD` consecutive **transport** failures (default 5, `0` disables), calls
are refused for `VMCP_BREAKER_COOLDOWN` (default 30s), then a single probe call decides. Any reply from the upstream, even an
error, counts as the upstream being alive and never trips the breaker.

## Retries

Retries are off by default. An operator with scoped upstream invocation-security
management permission can set `retry: once` on the upstream or an individual tool.
A tool override takes precedence; `never` disables an inherited retry. This permits
one retry with 50–250 ms jitter after a transport failure, within the call deadline.
Upstream `readOnlyHint` / `idempotentHint` annotations do not grant replay permission.
REST calls and calls bound to approval or caller-context verification are never
replayed automatically, even when `once` is configured. Review ambiguous outcomes
before manually repeating a write. See [Invocation security](Invocation-Security.md).

Ignored half-open probes release their slot immediately. Completion is tied to the
probe generation so a late result cannot change a replacement probe's state.

Critical supervised workers fail readiness and initiate graceful shutdown on panic.
The gateway does not resume potentially damaged worker state or log panic values.
Pending operations remain unknown until audit/replay reconciliation; no successful
outcome is fabricated. This does not recover OOM, SIGKILL or runtime fatal errors.

## Failover URLs

`fallbackUrls` are tried in order when the primary URL does not answer, for tool discovery, health checks and new agent
sessions. Configuration changes retire cached upstream clients, so an existing agent session uses the new connection settings on its next call. Without a configuration change, an upstream session stays on the URL it opened; newly established upstream sessions pick the first URL that works,
and with a black-holed primary each new session may wait up to 10 seconds before falling back.

## Health checks

Every `VMCP_HEALTH_INTERVAL` (default 30s) each node probes enabled remote
MCP upstreams with up to 16 concurrent probes. Local, REST and composite
upstreams are excluded. Breaker feedback is immediate. Each node writes up
to 64 results per statement and flushes partial groups every 100 ms or at
the end of the round. Each upstream still has its own per-node health row.
`GET /api/v1/upstreams` shows `health.state` (`healthy`, `degraded`, `unhealthy`, `unknown`) and per-node details
(latency, breaker state, last error); the UI lists them in the upstream panel. Probes feed the breaker as well.

## What is not shared

Breaker state and local rate-limit counters are per node. That is deliberate: it keeps the core free of extra
dependencies. A Redis-shared breaker is a possible future addition.

### Dual-revision MCP rollout

Deploy the dual-revision binaries to every control-plane, data-plane and Omni replica before enabling `VMCP_MCP_20260728=1`. Enable upstream negotiation on the control plane and data plane, then enable modern ingress on all public replicas before routing modern clients to them. The default retains legacy behavior. The switch covers synchronous Streamable HTTP tool workflows and published Virtual Server resources and prompts. Legacy SSE and REST retain their existing transports.

With modern ingress the replica handling each tool call owns its execution context. If the target requires an MCP session, that replica opens a private upstream session and closes it after the call. Independent calls can reach different replicas without sharing credentials, client capabilities or upstream application state. Legacy Virtual clients keep their existing PostgreSQL-backed logical sessions. No schema change is needed.

Drain traffic before shutdown. Abrupt replica loss can leave a legacy upstream session until its idle timeout and can leave a dispatched write with unknown outcome. Configure the load balancer to avoid replaying those POST requests. Client callbacks, subscriptions and cross-call application state require the legacy path in this release.

Each data-plane replica keeps its own five-minute upstream revision cache. The next call on an active Virtual session rechecks an expired preference using a separate discovery request. If the upstream still speaks the same revision, the replica keeps the existing session. On a revision change, new calls use the new connection and leased calls finish before the old upstream session closes. Modern synchronous invocations skip upstream logging setup on both cold and warm connections.

For a native tool configured with `retry=once`, the invocation loop owns the replay budget. An expired upstream session is retired and an unauthorized OAuth token is invalidated before a permitted retry. These recovery steps share the same limit of two tool dispatches per invocation.
