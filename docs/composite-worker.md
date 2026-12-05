# Archived composite worker pilot

The current data plane uses [embedded execution](composite-embedded.md). The instructions below apply only to the earlier pilot.

Pair **one gateway with one dedicated worker**. Use a stable private address.
Receipts are process-local. A round-robin service across replicas will invalidate
them. Leave `VMCP_COMPOSITE_WORKER_ADDR` unset to disable execution. Ordinary
REST and MCP tools work independently. Composite selections stay pending until
the local gateway has a matching acknowledgement.

Build with `go build ./cmd/composite-worker` in `core`, or use
`docker build --build-arg SERVICE=composite-worker -t vmcp-worker:pilot core`
from the repository root. Deploy the worker separately. Start with one CPU,
512 MiB, `GOMEMLIMIT=320MiB` and `GOMAXPROCS=1`. Enforce process limits
externally. Linear memory accounting excludes compiled code, buffers and Go heap.

| Setting | Gateway | Worker |
| --- | --- | --- |
| Address | VMCP_COMPOSITE_WORKER_ADDR (host:port) | VMCP_WORKER_ADDR (defaults to 127.0.0.1:8443) |
| Certificate chain file | VMCP_COMPOSITE_CLIENT_CERT | VMCP_WORKER_CERT |
| Private key file | VMCP_COMPOSITE_CLIENT_KEY | VMCP_WORKER_KEY |
| Trusted peer CA file | VMCP_COMPOSITE_WORKER_CA | VMCP_WORKER_CA |
| Exact peer DNS SAN | VMCP_COMPOSITE_WORKER_DNS | VMCP_GATEWAY_DNS |

Use PEM files, distinct identities, dedicated trust roots and client/server
certificate usages. Both peers require TLS 1.3 and HTTP/2. Restart to reload
certificates. Restrict ingress to the paired gateway. Deny outbound connections
from the worker, run non-root with a read-only filesystem and keep database,
service account and upstream credentials out of its environment and mounts.

## Publication and failure behavior

The gateway reads the pinned package from PostgreSQL during background preparation.
The worker checks the digest, contract, limits and reactor initialization. Compatible
publications share compiled code by WASM digest and memory limit. Isolated calls
create a fresh instance and may reuse cleared storage. Pooled calls exclusively
borrow an instance from that publication. State may survive across callers, so
enable pooling only for reviewed packages that can safely retain state.

The gateway rebuilds authorization and routing from every new snapshot. It
carries a live worker receipt forward only while the same publication remains
eligible with matching execution inputs. This applies to isolated and pooled
execution. An unrelated edit needs no package read, transfer, compilation or
extra worker slot. A new alias waits if all slots are already in use.

| Change | Effect |
| --- | --- |
| Unrelated upstream, server or credential edit | Keep the receipt. Apply current gateway authorization to new calls |
| Provider quota | Keep the receipt and enforce the new limits in the gateway |
| Plugin revision, settings, composite upstream version, ownership epoch, alias, authentication, masking, grant version or dependency pins | Require a matching new acknowledgement before discovery |
| Denied, disabled or invalid publication | Withdraw it. Returning after an observed eligibility gap starts a new publication, even if the previous worker lease still exists |

Composite upstream versions are conservative. Editing the definition can
reprepare sibling tools in that upstream. Changes to a REST provider version
or its security revision can still require binding review. The management
view shows desired state. Check discovery on each gateway during rollout.

Receipt reuse never extends a lease or authorizes an older snapshot. Artifact
reads remain fenced by the current database revision. A revision change during
an invocation can still interrupt dispatch or result delivery. No call is
automatically replayed. The gateway retains only the current publication's
identity across consecutive eligible snapshots.

The gateway checks leases every five seconds and rejects local receipts older
than 20 seconds. Each renewal has a two-second timeout. Transport failures also
signal an early background check. Concurrent signals can coalesce. Withdrawal
from discovery is asynchronous. A failed renewal invalidates the local handle
and cancels its callbacks. An uncertain receipt keeps its slot but cannot serve
calls. If the worker confirms that receipt for the still-desired publication,
the gateway installs a new handle without reading the package. A restarted
worker or expired lease requires background preparation. An abandoned worker
lease expires after 90 seconds.

After an unavailable transfer the gateway waits at least five seconds and
requires a recent successful capacity sample before retrying. Other preparation
failures normally back off for a minute. A probe alone never authorizes dispatch. Readiness changes can rebuild a snapshot at
the same database revision. These background operations can use SQL. Invocation
uses the in-memory ticket and retains existing authorization and audit checks.

Each call uses a separate bidirectional stream. The worker can request named
dependencies with JSON arguments. The gateway owns mapping, scope, authorization,
rate limits, credentials, HTTP, projection, masking and audit. It returns ordered
results. Messages are limited to 256 KiB and both peers enforce cumulative budgets.
Loss of the stream fails the call. The gateway never replays the composite call.
Both HTTP/2 peers probe after five seconds without incoming frames, allow three
seconds for the ping reply and bound stalled writes to five seconds. These
timers detect silent links. Actual recovery also depends on scheduling, other
traffic and reconciliation. The original call deadline still applies.

When the worker becomes unavailable during REST execution, the gateway returns
503 and records the possible partial execution in the audit outcome. Cancellation
cannot undo a provider side effect. Check the parent and step outcomes and
verify provider state before retrying. Disable automatic retries for these
requests in proxies and clients.

The pilot admits two publications, 128 MiB of reserved linear memory, one active
invocation, eight waiting and at most two concurrent REST steps. A publication is
one exposed tool on one virtual server. Pool reservations multiply instance count
by the memory limit. Excess publications stay pending. A configured parallel limit
above two is rejected. Multi-worker placement and fleet readiness reporting remain
open.

## Private REST certificates

The gateway executes every REST step with the selected provider's normal HTTP
client. Follow [Upstream TLS](Upstream-TLS.md) for corporate roots, per-provider
trust and client certificates. The worker only needs trust for the gateway peer.

## Diagnosing a gateway

Read the `composite` object in that gateway's existing `GET /readyz` response.
The top-level HTTP status still covers normal gateway readiness. A worker outage
can coexist with HTTP 200. Keep probes and metrics on the private operations network.

- `configured` distinguishes a disabled installation from an outage. `probe`
  describes the most recent authenticated worker sample. Sampling runs every
  five seconds, independently of preparation, with a two-second timeout. A
  failed probe removes capacity data. A sample older than 20 seconds becomes
  stale. Missing capacity means unknown. Probes never grant or renew access.
- `readyPublications` counts active mappings with a current local lease and
  authorization snapshot. `pendingPublications` includes mappings waiting for
  activation and expired leases. A failed probe and a still-valid lease can
  briefly overlap. `invalidTools` counts invalid definitions separately.
- Inspect `pendingReasons`. For `capacity`, check the two-publication limit.
  For `memory`, check the sum of reservations including pooled instances.
  For `artifact`, check the pinned version and database access. For `receipt`,
  check worker restarts and routing. For `tls`, check both peer names, chains
  and expiry. Some remote handshake failures appear as `unavailable`.
  For `snapshot`, inspect the gateway's authorization freshness.
- Search gateway logs for `composite publication` by server ID and tool. Preparation
  results include the current revision, the first continuous publication revision
  (`since_revision`), the settings revision, elapsed milliseconds
  and, on failure, the next retry time. An acknowledgement precedes discovery.
  Probe failures and recovery are logged on state changes.
- `capacity` reports loaded publications, shared compiled modules, reserved
  linear memory, admission slots, queue depth and preparation activity. Samples
  can miss short spikes. Use refusal counters to diagnose intermittent overload.

The operations dashboard and alert rules are available standalone and in the
Helm monitoring assets. Metrics use the `vmcp_composite_` prefix. Publication
names, caller identities, package hashes and raw errors are excluded. Both the
readiness extension and metric collection use local memory. The existing base
readiness checks still probe their dependencies.

| Metric suffix | Interpretation |
| --- | --- |
| `configured`, `worker_up`, `sample_age_seconds` | Local configuration, successful fresh sample and age of the last probe result |
| `publications_ready`, `publications_pending`, `pending_*`, `tools_invalid` | Local publication state and bounded reason counts |
| `memory_reserved_bytes`, `memory_limit_bytes`, `modules_compiled` | Reserved WASM memory and code sharing. Monitor container RSS separately |
| `calls_active`, `calls_waiting`, `calls_limit`, `waiting_limit` | Sampled concurrency and queue pressure |
| `prepare_total`, `prepare_failed_total`, `prepare_seconds_total` | Gateway attempts, failures and cumulative duration including artifact lookup |
| `leases_lost_total`, `release_failed_total` | Withdrawals on failed renewal and unconfirmed retirements |
| `leases_recovered_total` | Suspended receipts confirmed without preparing the package again |
| `invoke_<outcome>_total`, `renew_<outcome>_total` | Gateway exchange outcomes. A broken stream can appear as protocol failure. Callback errors outside the fixed categories use `other`. Use normal tool audit for the final caller outcome |
| `worker_init_failures`, `worker_execution_failures`, `worker_output_failures` | Sampled worker-lifetime gauges for instance startup, guest execution or exchange, and output validation failures. They reset independently on worker restart |

The supplied warning rules cover a configured worker down for 30 seconds,
publications pending for two minutes, and calls refused at capacity in the last
five minutes. Run `promtool test rules composite-alerts.test.yml` from
`deploy/observability` to verify alert timing and the disabled case.

## Local verification

Build the two-tool example generated by vmcp-tools with pooled eligibility.
Set VMCP_TEST_PLUGIN to the resulting absolute package path. From core, run
`go test -race -count=1 ./internal/workerwire ./internal/workerclient ./internal/wasmworker ./internal/controlplane`
with the normal disposable integration database settings. Without the package,
the real reactor tests skip. The in-process test checks private REST trust.
Linux also exercises SSL_CERT_FILE in a separate process.

TestCompositeWorkerFailures builds a worker with the local Go toolchain or uses
the absolute executable path in VMCP_TEST_WORKER_BINARY. It kills and restarts
the child process and interrupts real mTLS streams through a TCP proxy, including
one-way silent loss. It checks queued and active work, audit linkage, ordinary
REST availability and idle recovery. These tests do not verify pod isolation.
