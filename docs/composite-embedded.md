# Embedded composite REST execution

[Enable](#enable-composite-rest) · [Pool settings](#pool-settings) · [Version changes](#switch-or-roll-back-a-version) · [Revocation](#preparation-and-revocation) · [Operations](#operations) · [Test convergence](#test-replica-convergence)

The data plane runs checked WASM reactors locally using Wazero. Ordinary REST
and MCP calls bypass this runtime. For the console workflow, start with
[building and publishing a tool](Composite-REST.md). This page covers deployment and operation.

For a local console, gateway, MCP fixture and two REST services, follow the
[manual test and WASM guide](../deploy/manual/README.md).

## Enable Composite REST

Only enable trusted packages. For Compose set `VMCP_COMPOSITE_MEMORY_MIB`
and optionally `VMCP_COMPOSITE_MIN_IDLE`, then recreate the data plane.
For Helm, overlay `examples/composite.yaml` on production values or set
`runtime.composite.memoryMiB` and `runtime.composite.minIdle`. Existing raw
environment overrides work with the default zero chart values. Remove them
before setting a nonzero chart value. For Kustomize patch the same two
environment variables on the data-plane Deployment. Roll all replicas.

Check the private `/readyz` composite section per pod. A healthy gateway
can still have pending tools. Compare preparation failures, idle deficits,
reserved memory and container RSS using [pool metrics](OBSERVABILITY.md#embedded-wasm-pools).
Increase the pod limit if a single pod cannot fit its warm targets. Add replicas
for sustained concurrent demand only after allowing for repeated warm pools
and shared provider quotas. Test certificate trust on each replica.


Remove `VMCP_COMPOSITE_WORKER_ADDR` before starting the gateway. A non-empty
legacy address fails startup with migration guidance. Remove unused worker
credentials and mounts. Keep the normal gateway trust configuration for REST
providers, including any [private CA certificates](Upstream-TLS.md).

| Gateway setting | Default | Meaning |
|---|---:|---|
| `VMCP_COMPOSITE_MEMORY_MIB` | 0 | Positive pod-wide WASM linear memory budget in MiB enables execution. Zero leaves composite selections pending |
| `VMCP_COMPOSITE_MIN_IDLE` | 0 | Default idle target per security pool on each gateway. A version can override this, including with zero |

For example, a 512 MiB budget can reserve eight instances with a 64 MiB
ceiling. Setting minIdle to one across eight distinct pools would spend all
of that headroom. Allow room for bursts, preparation probes and overlapping
revisions. Reserve separate container memory for compiled code, HTTP buffers,
Go heap and ordinary traffic. The gateway shares CPU and process failure risk
with plugins. Only enable this for trusted packages. Scale the gateway itself.

## Package transition

Build the [gateway example](../tests/composite/customer) with `vmcp-tools composite-rest build`. Both build and
source-based mock always check the target dependency graph. Existing projects need the template's
`vmcp_reset() i32` wrapper and current SDK. Test the actual artifact with
`vmcp-tools composite-rest mock --package plugin.vmcp`. Publish a new immutable package version
when changing the artifact. The source marker is an unsigned declaration.
Upload rejects legacy c0, unchecked packages and missing or incompatible reset
exports. Existing checked c1 artifacts with the reset export need no rebuild.
The CLI mock and gateway also exercise reset on a disposable instance.

Follow the [fresh database requirement](Deployment.md#v3-installation-boundary).
Review each version for safe
reuse before uploading it again.

## WASI services and deadlines

The gateway and the matching vmcp-tools composite-rest mock run checked c1 packages with
the same host services. Existing c1 packages pick up the change when the
host is updated. Retest packages that use dates, random values or timers.

| Guest operation | Host behavior |
|---|---|
| `random_get` | Reads from Go's `crypto/rand.Reader`. Fresh instances no longer start with the same predictable byte sequence. Use `crypto/rand` for security-sensitive randomness. |
| Realtime clock | Reads the host wall clock. It may move when the system clock is corrected. |
| Monotonic clock | Measures elapsed time. Never compare its absolute values across hosts. |
| Relative timer wait | Waits consume the current phase's time budget. Cancellation wakes the wait during initialization, invocation or reset. |

Initialization has a three-second ceiling. The gateway applies the configured
invocation deadline and a separate 100 ms reset deadline. A failed reset
retires the instance. A successful operation is never replayed just because
cleanup failed. The mock uses a five-second scenario deadline and reports
reset failures to the author. Keep exact mock outputs repeatable by passing
business dates or identifiers explicitly where appropriate.

These services do not grant filesystem mounts, environment variables, sockets
or gateway credentials. They do not erase guest globals. Only deploy reviewed
code. Linear memory accounting excludes compiled code, WASM tables and host
buffers. Check pod RSS during rollout as well as the reservation gauges.

## Pool settings

In **Upstreams → Manage plugins**, set limits during upload or edit a saved
version. Each gateway applies changes on its next snapshot. Changing settings
retires the old pools and can interrupt calls. Never automatically replay an
interrupted call. The provider may already have completed it.

The following example overrides the gateway default with two warm instances.

```json
{
  "memoryMiB": 64,
  "calls": 4,
  "parallel": 2,
  "timeoutMs": 2000,
  "bytes": 1048576,
  "pool": {
    "minIdle": 2,
    "retainMiB": 32,
    "idleSeconds": 60,
    "lifetimeSeconds": 1800,
    "uses": 10000
  }
}
```

| Pool field | Default | Effect |
|---|---:|---|
| `minIdle` | Inherit | Omit to follow the pod setting. An explicit 0 disables background warmup. Values through 4096 are supported. Each security pool replenishes independently within the shared budget. |
| `retainMiB` | 0 | Zero follows the instance ceiling. A positive threshold must fit between the module minimum and that ceiling. Discard instances exceeding it after use. Warm pools must also fit the initialized module after reset. |
| `idleSeconds` | 60 | Retire surplus idle instances after this interval. |
| `lifetimeSeconds` | 1800 | Retire aged instances when idle or returned. Must cover the idle timeout. |
| `uses` | 10000 | Retire after this many uses, including instances needed for the warm target. |

The example reserves 128 MiB of linear memory capacity per warm pool even
when both instances use less than 32 MiB. Three independent pools target
384 MiB per pod. Pools can grow beyond the target and refill is asynchronous.
Capacity pressure can leave publications pending or cause calls to be refused.

**Estimate warm memory per gateway pod** sums the targets for enabled versions.
Enter the deployment default and budget. The initial pool counts assume one
pool per saved selection on enabled upstreams. Adjust for sharing, ineligible
selections and planned deployments. These inputs are local estimates. Check
[OpenTelemetry](OBSERVABILITY.md#embedded-wasm-pools) for each pod's actual
reservations, warm target and deficit.

Reset clears SDK-owned state. It cannot guarantee that every byte of the
previous request disappears from guest memory. Do not deploy a package whose
security requirements prohibit reuse.

## Switch or roll back a version

Upload the new package as a separate version. Review its settings and safety
for reuse, then select it on the composite upstream and save the REST
bindings. Upload alone leaves the active version unchanged. To roll back,
select the previous version and save again. Check grants after either change.

Each gateway switches when it observes the new snapshot. It withdraws the old
handles and cancels outstanding work. A tool may briefly disappear from discovery
until the new package passes preparation. An invalid or over-budget
replacement stays pending. There is no automatic fallback or replay. Check
`pendingReasons` on each replica. A rollback uses fresh instance memory.

Idle instances and the retiring pool's warm target are released first.
Outstanding callbacks can take time to unwind after cancellation. Their memory
remains charged until disposal, and the last reference to compiled code is
released only after the pool drains. With sufficient headroom the new version
can serve during cleanup. Otherwise preparation retries as capacity returns.
Gateway shutdown waits for retirement. Track `vmcp_wasm_plugin_draining_pools`
alongside reserved bytes and active instances by version.

## Preparation and revocation

- The background reconciler reads a pinned artifact under the snapshot revision
  fence. A resident artifact digest and compatible memory limit avoid another
  package read. Different packages with identical WASM and memory ceilings can
  share compiled code after independent manifest and export checks.
- Live memory has a narrower scope. Siblings must match the virtual server,
  composite upstream, tenant and ownership epochs, plugin and setting versions,
  authentication, masking, exact dependency binding digest and continuous
  eligibility revision. Individually granted publications stay separate.
  Different REST bindings therefore often share code but use separate pools.
- A disposable, budgeted instance must initialize and reset before the pool
  becomes eligible. Warm refill runs asynchronously. Readiness changes trigger
  a database revision check. At the same confirmed revision the gateway
  rebuilds affected catalogs from eligible plans in memory, including guidance
  that references tools. A newer revision requires a full load. Failed checks
  cannot extend authorization freshness. Unrelated edits preserve live handles. Revoking
  a member cancels its group, including outstanding REST callbacks. Remaining
  siblings prepare clean memory. A retired handle cannot become valid again.
- Calls use the current snapshot, an exclusive local instance and direct Go
  callbacks into the existing REST executor. Step authorization, provider
  policy, TLS, projection, masking and audit stay in the gateway. The runtime
  lookup adds no SQL. Existing session, authorization refresh and audit costs
  still depend on the request and configuration.

## Operations

Inspect the private `/readyz` composite section on each gateway. A pending
composite publication does not make ordinary tools unavailable. Check
`pendingReasons` for disabled execution, stale snapshot,
package or reset rejection, preparation timeout, artifact access or capacity.
The management catalog describes desired state. MCP discovery reflects local
readiness. Use the [OpenTelemetry pool metrics](OBSERVABILITY.md#embedded-wasm-pools)
for actual memory reservations and idle deficits. The bundled dashboard shows pool
activity, plugin memory and failures. Alerts cover pending publications,
capacity rejections and reset failures.

For the integration test, set `VMCP_TEST_DATABASE_URL` to a disposable
PostgreSQL server and `VMCP_TEST_RESET_PLUGIN` to the absolute path of the
checked two-tool TinyGo template package. From core run
`go test -race -count=1 -run TestEmbeddedComposite ./internal/controlplane`.

## Test replica convergence

Run the following from the repository root with Docker, kind, kubectl, OpenSSL
and Go installed. Use a checked two-tool TinyGo template package with reset.

```sh
VMCP_TEST_RESET_PLUGIN=/absolute/path/plugin.vmcp scripts/test-composite-pods.sh
```

The script creates a disposable single-node kind cluster with a separate
kubeconfig, PostgreSQL 17, Redis 7, two production gateway processes in distinct pods
and a test pod hosting the control API and REST fixture. It removes the
cluster on exit. The credentials and database permission changes belong
only to this isolated fixture. The script requires Docker support for
`docker save --platform` and uses the default kind pod and service networks.

The test cuts one gateway's PostgreSQL connections, including LISTEN, and
blocks reconnects. It checks recovery both with an unchanged revision and
after disabling the plugin. A separate case lets the gateway read the revision
but denies reading upstream configuration during a provider permission change.
The test checks cancellation at the provider, denial without another REST
request, explicit binding review and successful recovery. It uses stateless
MCP and a five-second freshness limit. See the [authorization rules](AUTHORIZATION_CONSISTENCY.md).

The same test exercises [REST target quotas](REST-API.md#rest-target-quotas)
through two virtual servers. Direct and composite traffic can each exhaust
the other path's local concurrency capacity while the second pod remains
available. Both pods draw from one Redis rate bucket. The fixture counts
provider requests to verify that rejected calls never reach it.
