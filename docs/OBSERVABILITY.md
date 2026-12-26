# Operations and measured baseline

[OpenTelemetry](#opentelemetry) · [WASM pools](#embedded-wasm-pools) · [Database and quotas](#database-and-quota-budgets) · [Maintenance](#background-maintenance-metrics) · [Readiness](#readiness-hardening-signals)

Control-plane, data-plane and omni-mcp serve Prometheus text at `/metrics`. Restrict this endpoint to the
monitoring network. HTTP histogram labels are one of `api`, `mcp`, `probe` or
`other`; paths, query parameters, methods supplied by callers,
subjects and credentials are never HTTP histogram labels. Separate operation
families below use configured virtual-server/upstream/tool names. Active HTTP requests cover current
MCP calls; `streams_active` reports downstream SSE streams. Data-plane
metrics include sessions, snapshot confirmation age/revision and last refresh
latency, listener reconnects, aggregate breaker states, pool acquisition counts,
cumulative wait time, audit failures/loss/queue and durable incomplete age.
Each plane samples the exact incomplete-operation count at startup. After
each attempt it waits 30 times the query duration, bounded to 30–120 seconds.
The query timeout is five seconds. Prometheus and OTLP read the same in-memory
sample. A failed refresh removes both backlog gauges. Monitor the last successful
sample timestamp and failure counter alongside backlog age.

Exporters log receipt counts once a minute. Set `VMCP_AUDIT_EXPORT_METRICS_ADDR`
on a private listener to expose receipt counts, oldest undelivered age and sample
availability. See [audit operations](AUDIT_OPERATIONS.md).

Import [the Grafana dashboard](../deploy/observability/dashboard.json) and load
[Prometheus rules](../deploy/observability/alerts.yml). Change the stale-age alert
when changing `VMCP_AUTH_MAX_STALE`. Histogram p95/p99 are estimates. Pool acquire
seconds includes successful acquisition overhead, not solely saturation delay;
compare empty/cancelled acquire counts and utilization. A failed metrics scrape
is itself an alert condition; missing audit samples do not mean zero backlog.

## OpenTelemetry

The three services expose their existing metrics at the private `/metrics` endpoint
and write JSON logs to stdout by default. Set one environment variable on each
service to export metrics, logs and traces directly to a Collector with an
OTLP/HTTP protobuf receiver and pipelines for all three signals.

```sh
OTEL_EXPORTER_OTLP_ENDPOINT=https://collector.example:4318
```

With HTTP/protobuf (the default), the SDK appends `/v1/metrics`, `/v1/logs` and `/v1/traces` to the common endpoint.
For a single signal, configure only its full URL, e.g.
`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=https://collector.example:4318/v1/traces`.

For a Collector with an OTLP/gRPC receiver, set both variables on each service.

```sh
OTEL_EXPORTER_OTLP_PROTOCOL=grpc
OTEL_EXPORTER_OTLP_ENDPOINT=https://collector.example:4317
```

Use the receiver address for gRPC. Signal-specific HTTP paths apply only to
HTTP/protobuf. To mix transports, configure the protocol and matching endpoint
for the individual signal, for example `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` and
`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`.

Signal-specific protocols and endpoints take precedence over their common settings. A signal with no destination stays
local. `OTEL_{TRACES,LOGS,METRICS}_EXPORTER=none` disables the corresponding
remote output when a common endpoint is set. Keep one ingestion path per signal
per backend to avoid double-counting scrapes or duplicating stdout logs.

Use standard SDK settings for exporter headers, TLS certificates, timeouts,
`OTEL_METRIC_EXPORT_INTERVAL` (milliseconds), `OTEL_RESOURCE_ATTRIBUTES`
and `OTEL_SERVICE_NAME`. Service names default to `vmcp-control-plane`,
`vmcp-data-plane` and `vmcp-omni-mcp`. Send credentials through secret-backed
environment variables. Helm accepts these settings through the service environment
and requires collector egress when NetworkPolicy is enabled.

Existing deployments using `VMCP_OTEL_ENABLED=true` and a traces endpoint
continue exporting traces. Explicit `VMCP_OTEL_ENABLED=false` or
`OTEL_SDK_DISABLED=true` disables remote exports and preserves local scrape
and stdout output. Sampling defaults to the local trace-ID ratio of 1.0 (100%) when trace export is enabled.
`OTEL_TRACES_SAMPLER` and `OTEL_TRACES_SAMPLER_ARG` select an SDK sampler
and take precedence over the legacy `VMCP_OTEL_SAMPLE_RATIO`.

Each application request passing through HTTP telemetry receives a server-issued
`X-Request-Id`. Find its completion in pod stdout by `request_id`. Completion
logs include route class, status and duration at INFO, server errors at ERROR
and normal probes at DEBUG. Request-scoped logs also carry `trace_id` and
`span_id` when available. Early virtual-server authentication denials carry
the HTTP request ID in audit even without a trace exporter. A recognized
`Mcp-Method` header is explicitly identified as client-reported. Authentication
can reject the request before the JSON-RPC body is read.

The shared guarded HTTP transport creates a client span per outbound attempt
through receipt of the response headers. Guarded upstreams receive the current
W3C `traceparent` by default when a valid trace context exists. Set
`VMCP_TRACE_PROPAGATION=disabled` on the calling plane to suppress it.
The other accepted value is `enabled`. Guarded requests strip supplied trace
headers, baggage and tracestate. The trusted internal Omni bridge propagates
trace context separately. Egress allowlists and redirect policy still apply.

At the default ratio the collector can receive about ten times as many traces
as at the previous 0.1 ratio for the same workload. Span count, SQL size and
exporter throughput determine the actual volume. Collector-side tail sampling
requires routing all spans of a trace to the same sampling collector. Operators
can lower the SDK ratio to reduce application and transport costs.

For traced operations, PostgreSQL pool acquisition and query execution have
separate client spans. Query spans and batch query events expose the parameterized
SQL template in `db.query.text`, capped at 4096 bytes. Bind arguments, DSNs and
database error messages are excluded. The `db.client.operation.duration` histogram
measures query and batch duration in seconds, including operations outside sampled
traces. The guarded transport records time through receipt of response headers in
`http.client.request.duration`. MCP dispatches increment `vmcp_mcp_requests_total`
with a bounded method label.
Compare these timings with pool saturation metrics. A virtual tool-call span
records the MCP outcome even if HTTP returns 200. Omni search spans record
the search mode and result count. Discovery workers record their outcome and
phase on the discovery span.

Bounded asynchronous log and trace batches can drop telemetry during
outages. Collector availability is independent of readiness and durable audit.
Each process allows up to three seconds for telemetry shutdown.

For each gateway, compare `vmcp_snapshot_observed_revision` with
`vmcp_snapshot_revision`. A persistent positive difference means the gateway
has seen a newer revision than it has loaded. Check `vmcp_composite_pending_snapshot`
and the local ready endpoint. Also compare revisions across replicas and watch
`vmcp_snapshot_age_seconds`. A disconnected replica can have equal local
revision gauges while other replicas have advanced. These observations use
the existing in-memory snapshot.

## Embedded WASM pools

The [embedded gateway](composite-embedded.md) exports these series when its
WASM memory budget is enabled. Create one budget per gateway after telemetry startup,
close its pools and then close the budget before SDK shutdown. The
`vmcp/wasm` meter uses the application provider, private Prometheus reader and
configured OTLP exporter. Collection reads local memory and never queries SQL.

All names below start with `vmcp_wasm_`. Plugin series use the host package
record ID (`plugin_id`) and version (`plugin_version`). Independent security
pools for one record contribute to the same series. A surplus in one pool
cannot hide another pool's deficit. Closing the last pool removes that
version's observations. A later activation starts fresh counters.

| Metric suffix | Meaning |
|---|---|
| `budget_bytes`, `reserved_bytes`, `warm_target_bytes` | Pod linear memory limit, current reservations and sum of minIdle times each instance ceiling. The target is already accounted for when warm instances exist |
| `plugin_active`, `plugin_idle`, `plugin_creating` | Non-idle live instances including reset or disposal, ready idle instances and ongoing initialization |
| `plugin_draining_pools` | Retired pools awaiting cleanup by plugin version. Compare with active instances and reserved bytes during a switch. The series disappears after the last pool for that version closes |
| `plugin_min_idle`, `plugin_idle_deficit` | Target and missing warm instances across scopes |
| `plugin_reserved_bytes` | Sum of instance ceilings including initialization |
| `plugin_linear_bytes`, `plugin_idle_bytes`, `plugin_largest_bytes` | Last observed linear memory across instances, idle subset and largest individual size. Samples at creation and return can lag growth during a call |
| `plugin_events_total` | Bounded `event` values include created, reused, init_failed, reset_failed, rejected, refill_blocked, expired, oversized, call_failed and reclaimed. Reclaimed counts surplus closed in the donor pool |
| `failures_total` | Pod failures by `reason` for invalid reset export, failed preparation probe or failed return reset. Remains visible when a failed pool disappears |
| `checkout_seconds`, `reset_seconds` | Pod histograms. Checkout includes cold creation and pressure handling. Reset includes disposable preparation probes |
| `prepare_seconds` | One sample per embedded pool preparation attempt. Includes artifact reads and compilation on cache misses, initialization and the reset probe. Asynchronous warm refill runs separately. |
| `invoke_seconds` | One sample per embedded invocation, from input checks through checkout, guest execution, host callbacks, output validation and instance return. Gateway work outside the embedded runtime is excluded. |
| `rest_wait_seconds` | One sample per invocation, including zero when no REST batch ran. Sums elapsed time inside synchronous host callbacks, including policy checks, scheduling and response projection. A parallel batch contributes its wall time once. |

The three duration histograms use seconds and the bounded pod-level label
`outcome` (`success` or `error` at the measured boundary). They use the existing
OpenTelemetry provider and issue no database queries. Keeping plugin names,
versions and request data out of synchronous histograms avoids retaining
series for retired packages. The plugin memory and lifecycle observations
above still identify individual versions.

For the share of successful embedded execution time spent waiting on REST,
divide the rate of `vmcp_wasm_rest_wait_seconds_sum` by the rate of
`vmcp_wasm_invoke_seconds_sum` over the same interval and pod, filtering
both to successful calls. Only interpret the ratio when the denominator is
positive. Subtracting independently calculated percentiles is misleading.

Compare reservations with pod working set, RSS, Go heap, GC and throttling.
Compiled code, host buffers and allocator overhead fall outside the linear
memory budget. Physical memory can remain resident after a reservation ends.

Example PromQL for a persistent warm deficit and recent capacity rejections,
using the pod labels supplied by your scraper.

```promql
min_over_time(vmcp_wasm_plugin_idle_deficit[5m]) > 0
rate(vmcp_wasm_plugin_events_total{event="rejected"}[5m])
vmcp_wasm_reserved_bytes / vmcp_wasm_budget_bytes
```

If the warm target alone nearly consumes the budget on idle pods, tune minIdle
or increase per-pod memory and its budget together. Adding replicas duplicates
the same warm target. If rejection and checkout latency rise with active traffic,
check upstream latency and quotas before scaling out. During rollout, leave
headroom for a new revision's disposable probe as well as old active calls.

## Database and quota budgets

`VMCP_DB_MAX_CONNS=16`, `VMCP_DB_MIN_CONNS=2`, and
`VMCP_DB_ACQUIRE_TIMEOUT=2s` apply to each plane's request pool. Max must be 2–1000,
min 0–max, and acquisition timeout positive and at most 30s. Connection attempts
and startup ping have five-second budgets. Connections retire after an hour and
idle connections after five minutes. URL pool min/max options are overridden by
these explicit environment settings. The connection-acquisition deadline ends
at acquisition; it does not truncate an admitted SQL statement or a healthy SSE
stream. Existing caller deadlines still bound query execution.

Each data-plane node also opens **one dedicated direct LISTEN connection** outside
its pool. Set `VMCP_DB_LISTENER_URL` to direct PostgreSQL when the ordinary URL is
PgBouncer transaction pooling. LISTEN must use a direct connection or verified
session pooling; transaction pooling is unsupported for the listener. Budget
`DP replicas × (max pool + 2 listeners) + CP replicas × max pool`, plus migrations,
backup, monitoring and reserved administration connections. Four DP replicas and
two CP replicas at defaults allow 100 application connections. These defaults
are conservative initial settings, not measured production capacity guarantees.

Listener loss increments a counter and reconnects after two seconds; polling
continues, and stale authorization fails closed. Data-plane readiness checks
snapshot freshness, writable-primary database availability and draining state.
Strict quota mode additionally checks Redis on readiness, so recovery does not
depend on receiving requests while unready. Liveness stays dependency independent.
A writable-primary probe can succeed after the writer loses INSERT permission.
Strict admission then blocks protected dispatch. Relax can lose evidence, so
alert on write failures and dropped records independently of readiness.

With Redis, `VMCP_REDIS_FAILURE_POLICY=local` (default) falls back to per-node
buckets. `strict` denies configured quotas during Redis failure and marks the
node unready. Without configured quotas, no global quota is implied. Redis is
never a session/configuration/audit source of truth. Independent local counters
can multiply allowed throughput by replica count. Automated regression tests
exercise quota outage, listener termination/reconnection, pool exhaustion and
snapshot freshness; actual PostgreSQL primary promotion/backup restore remains
part of [deployment acceptance](PRODUCTION_DEPLOYMENT.md#availability-and-disaster-recovery-acceptance).

## Background maintenance metrics

Both planes expose `vmcp_background_operations_total{activity,outcome}` for
background maintenance. Labels are fixed and never contain identities, session
IDs, resource URIs, payloads or raw error messages. Discovery uses
`activity="discovery"` and outcomes `changed`, `unchanged`, `error`, `cancelled`;
subscription workers use `activity="subscription"` and their final `ok`, `error`,
`cancelled` outcome when they exit. Counters reset on process restart.

Routine polling, reconnects and lease maintenance use operational logs and this
counter, rather than audit lifecycles. Only meaningful discovered catalog changes
produce `upstream.catalog_changed` audit mutations. Client MCP calls and explicit
administrative operations retain their existing auditing. See [Audit log](Audit-Log.md).

## Virtual server and upstream metrics

Data planes additionally expose the following families. Each family has a
`_total` counter with `outcome`, an `_active` gauge without outcome, and a
`_duration_seconds` histogram (`_bucket`, `_count`, `_sum`) without outcome:

- `vmcp_virtual_requests`: label `virtual_server`. HTTP requests (POST, GET SSE,
  DELETE) to configured virtual server routes, including authentication failures.
  HTTP status >=400 is `error`; HTTP 200 MCP errors remain HTTP `ok` here.
  Streaming duration is the HTTP connection lifetime.
- `vmcp_virtual_tool_calls`: labels `virtual_server`, `tool`. Resolved tool
  invocations, using the exposed/aliased tool name. Includes configured blocked
  tools, policy/quota denials and upstream/result failures. `outcome` is `ok`,
  `tool_error`, `denied` or `error`; failed audit outcome persistence is an error.
  Durable SSE workers record the operation once, independent of replay clients.
- `vmcp_upstream_requests`: labels `upstream`, `method`, `tool`. Gateway tool
  attempts use the original upstream tool name. Curated resource read, prompt
  get and completion dispatch use an empty tool label, never the resource URI.
  Duration includes upstream session acquisition/setup and the response. Outcomes
  are `ok`, `tool_error`, `error` or `cancelled`. Outer resilience retries count
  separately; internal OAuth/session recovery is included within an observation,
  so these are not physical HTTP packet/request counts. Policy/quota/open-breaker rejections that never enter an upstream attempt do
  not create upstream observations. Reauthorization/setup failures inside an
  entered attempt are counted as errors.

These are per-process counters; aggregate across the two scrape instances with
`sum by (virtual_server,tool,outcome)` or `sum by (upstream,method,tool,outcome)`.
They are not unique-user counts, billing records or audit evidence. Upstream
initialization/discovery/health probes, client feature callbacks and background
subscription maintenance are not independently instrumented by these families.
Unauthorized/unknown tool names never become labels; unknown virtual routes remain
in aggregate HTTP metrics only. Resource/prompt identities, arguments, results,
credentials, user IDs and raw error text are excluded.

Configured names themselves may be sensitive metadata. Restrict `/metrics`,
Prometheus and Grafana accordingly. Each data-plane registry admits at most 2,048
operation label sets plus three family overflow sets. Additional new sets and
configured names longer than 256 bytes use `__overflow__` labels and increment
`vmcp_operation_label_overflows_total`. Do not use that reserved value in names.
Inactive sets expire after one hour (cleanup runs at most once per minute);
active observations are retained. Counter resets/series disappearance can follow
restarts and expiry. Prometheus retention still governs previously scraped names.
Metric families appear after matching work occurs; an empty tool dashboard before
traffic is expected. HTTP latency and semantic tool latency measure different work.

See [benchmark monitoring](../benchmark/README.md#monitoring) for provisioned
Prometheus/Grafana, scrape targets, dashboards, alert evaluation and a repeatable
real-stack check. Alerts are evaluated by Prometheus; no notification receiver is
configured in the local sandbox.

## Readiness hardening signals

`VMCP_LOG_LEVEL` selects DEBUG, INFO (default), WARN or ERROR at startup for the
control plane, data plane, Omni and audit exporters. Invalid values fail startup.
Request-scoped logs carry the request ID and available trace and span IDs.
OTLP uses native trace and span fields. Keep these IDs when reporting a failure.

### Agent JWT denylist

OAuth-enabled data planes expose three per-process series. Use the pod target
label to identify replicas that have fallen behind.

| Metric | Meaning |
| --- | --- |
| `vmcp_jwt_denylist_entries` | Entries in the last complete snapshot. Entries that expire between reads are ignored immediately and removed on the next successful read. |
| `vmcp_jwt_denylist_refresh_errors_total` | Failed reads since process startup. |
| `vmcp_jwt_denylist_last_success_timestamp_seconds` | Unix time of the last complete read, or zero before the first success. |

Use `vmcp_jwt_denylist_last_success_timestamp_seconds == 0` to detect pods
without a successful read. For other pods, compute the age in seconds with
`time() - (vmcp_jwt_denylist_last_success_timestamp_seconds > 0)`.
The default refresh interval is one minute. A failed refresh keeps the previous
list, even if that list is empty. See [security operations](SECURITY_OPERATIONS.md#agent-jwt-revocation).

### Diagnosing operational errors

Look for `error` or the existing `err` field in JSON and OTLP logs. These fields
carry readable causes, including unclassified third-party errors. Use the event
message, stage and reason for alerts. Free text can change between driver versions.
Do not use it as a metric label. If a previous alert matched a Go type or the
old listener warning, update the filter.

| Event | What to check |
| --- | --- |
| PostgreSQL configuration listener failed | Inspect `stage` (configuration parsing, connection, LISTEN or notification wait), `error`, `attempt_ms`, `fallback`, `poll_interval_ms` and `retry_in_ms`. Polling continues independently. A closed socket alone cannot identify which peer or intermediary closed it. |
| snapshot refresh failed | Check PostgreSQL access, the observed revision and `max_stale_ms`. Monitor `/readyz` for expired authorization data. |
| JWT denylist refreshed | Check the loaded `entries` count and `duration_ms` at INFO. |
| JWT denylist refresh failed | Inspect `error` and `duration_ms` at WARN. When `initial` is true the pod has never loaded the denylist. |
| access token verification dependency failed | Check `stage` for `jwks_fetch` or `revocation_check` and compare `duration_ms` with dependency timeouts. A 401 alone does not distinguish these cases. |
| virtual server access denied | For JWT rejections inspect the verification stage and cause at INFO. The caller still receives a generic denial. |
| Redis shared quota check failed | `fallback` shows whether this check used per-node limits or denied access. |
| audit publication failed | Inspect the destination error and attempt number. Check delivery receipts separately for dead or pending events. |

The listener, snapshot refresh, Redis quota checks, delivery maintenance,
mock reconciliation, health recording and audit exporter operations report
the first failure and summarize repeats of the same reason at most once a
minute per operation. A change of reason can produce an earlier log.
The next successful observation emits an INFO recovery event. Its
`downtime_ms` measures time between observations, and `suppressed_failures`
counts repeats since the previous report. Unknown causes share one reason.
Retry schedules and enforcement policies are independent of log suppression.

Error text is limited to 2048 UTF-8 bytes. Control characters are replaced
with spaces. The formatter keeps URL schemes and hosts with optional ports,
drops paths and queries, masks recognizable credentials and omits malformed
PostgreSQL connection strings. It may discard the remainder after a sensitive
field. Treat logs as restricted operational data. Arbitrary vendor text can
still contain personal information or unlabeled secrets. Limit access and
retention in both stdout collectors and OTLP destinations.

For new log calls, use context-aware logging, a stable event message and an
error attribute. Keep raw request bodies, headers, tool arguments, responses
and credentials out of messages and arbitrary fields. Preserve underlying
errors across internal boundaries and render client responses separately.

Core `/metrics` additionally exposes `go_goroutines`, `go_memstats_heap_alloc_bytes`,
`go_memstats_alloc_bytes_total` and `go_gc_cycles_total`. Delivery renew outcomes use
`vmcp_background_operations_total{activity="delivery_renew",outcome="ok|error|cancelled"}`.
Existing pool acquire/wait and breaker-state metrics remain available. Measure
these with long-running operations and a single hot virtual server before changing
lease intervals, admission locking or authorization caching.

Each audit exporter optionally serves `/metrics` at
`VMCP_AUDIT_EXPORT_METRICS_ADDR` (for example `:9091`; disabled when unset). Expose
this listener only on a private monitoring network. It exports fixed-state receipt
counts, oldest pending age (including unclaimed events), sample age and collection
availability. Collection is bounded to five seconds and occurs once a minute;
scrapes read cached data and never query PostgreSQL. Alert on dead receipts,
growing pending age, unavailable samples and stale sample age. Broker delivery
acknowledgement remains independent of monitoring.

`vmcp_breaker_oldest_probe_seconds` shows the oldest active half-open probe
without per-upstream labels.

### Pod-local admission protection

`vmcp_delivery_admission_lock_seconds_total`, `vmcp_delivery_admission_lock_calls_total` and
`vmcp_delivery_admission_lock_errors_total` are deprecated compatibility counters that
remain zero: the DB capacity advisory lock and active-operation count have been
removed. Historical values describe older binaries. Fencing and lease metrics
remain meaningful. Monitor HTTP 429s, runtime memory/CPU and upstream waiters when
tuning the per-pod Settings limits; replica count multiplies aggregate allowance.
