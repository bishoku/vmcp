# C0 decision on gateway isolation and worker capacity

**Run wazero in a dedicated worker pod for both isolated and pooled execution.**
Keep the virtual server, authorization, REST transport and audit in the gateway.
The [v3 plan](../../COMPOSITE_REST_V3_PLAN.md) describes the internal call path.
The [worker prototype](worker.go) enforces process-wide admission and reservations.
Production transport, deployment and placement remain future work.

## What was exercised

The [mixed test](testdata/mixed/mixed_test.go) runs inside the existing Go e2e
package through a temporary build overlay. Production dependencies are unchanged.
Linux arm64 containers on local Docker, Go 1.27.4 host build, PostgreSQL 16 in
its own container, the checked Go overview reactor and wazero 1.12.0.

- Eight warmed HTTP clients issue actual virtual-server tools/call requests.
  Half target a REST answer fixture and half an MCP add fixture. Both upstream
  servers run on loopback. The virtual handler uses an agent key, a pinned
  database snapshot, PostgreSQL sessions and relax metadata audit.
- Each run schedules 1,000 calls at 200/s. Scheduled latency includes late starts
  and client backlog. Service latency starts at the client call. The generator
  and upstream fixtures share gateway CPU. This amplifies scheduling effects.
- Guest pressure continuously runs the four-step overview with in-memory targets.
  Embedded runs share the gateway process. Separate runs add a network-disabled
  container on the same Docker host. No gateway-to-worker RPC exists in this
  test. These results measure interference with ordinary traffic. Composite
  network latency, serialization costs and end-to-end throughput remain unknown.
- Gateway limits are 2 CPUs and 512 MiB. Separate workers get an additional
  1 CPU and 512 MiB. GOMAXPROCS matches each CPU limit. GOMEMLIMIT is 320 MiB.
  Separate execution costs extra capacity. The comparison does not hold total
  CPU constant. Tests are short local cgroup runs without Kubernetes scheduling.
  Some local build and test activity overlapped. Repeat on deployment hardware.

## Ordinary traffic

Medians of three runs per condition. Times in ms. Each peak is gateway cgroup
memory including startup. The guarded worker run used two resident publications
and the shared pilot budget. It was collected as a follow-up with the same
gateway workload. [Individual observations](mixed-samples.csv) retain each run.

| Guest placement and concurrency | Scheduled p50 | p95 | p99 | Service p99 | Gateway peak MiB |
|---|---:|---:|---:|---:|---:|
| No guest | 1.784 | 2.583 | 2.948 | 1.432 | 49 |
| Embedded isolated, 1 | 1.922 | 3.886 | 4.049 | 3.627 | 125 |
| Embedded pooled, 1 | 1.074 | 2.629 | 2.971 | 2.266 | 165 |
| Embedded isolated, 2 | 107.030 | 357.489 | 459.194 | 172.636 | 133 |
| Embedded pooled, 2 | 14.673 | 56.491 | 70.474 | 70.444 | 199 |
| Separate pooled, 1 | 1.072 | 2.467 | 2.701 | 0.796 | 44 |
| Separate pooled, shared worker budget | 1.136 | 2.420 | 2.576 | 0.601 | 43 |

All 21,000 scheduled calls completed with exactly one foreground SQL statement
each. The audit runtime drained without reported drops. Asynchronous journal
writes are excluded from that SQL count. The existing session/stateless and
strict/relax SQL budget suite also passed. No composite SQL claim follows from
this experiment.

One embedded pooled caller was close to baseline at this load. With two busy
guests both modes delayed ordinary calls, including measured service time.
Separate execution kept ordinary latency near baseline. Small differences below
baseline are run variability. The decision also protects the gateway from guest
compilation spikes, process failure and non-cooperative workloads. A separate
process inside the same resource limit would still compete for that budget.

## Idle publication cost

One warm pooled instance per independent host, same artifact, sequential
compiles. Samples follow explicit GC and memory release. Each host currently
owns a runtime and compiled module. Cgroup memory includes more than Go heap.
Peak is cumulative within this process.

| Resident hosts | Go heap MiB | Current cgroup MiB | Peak MiB |
|---:|---:|---:|---:|
| 1 | 11.5 | 90 | 111 |
| 2 | 21.5 | 132 | 170 |
| 4 | 41.4 | 207 | 261 |
| 7 | 71.4 | 308 | 362 |
| All closed and references released | 1.5 | 69 | 362 |

The observed incremental cost is about 36 MiB per publication here. An idle
reactor timeout cannot reclaim a still-referenced compiled host. Placement must
also unload unused publications. The subsequent [worker cache experiment](SHARING.md)
implements sharing across compatible revisions and repeats this comparison. Never share live guest state across scopes.

## Initial worker profile

Use one worker process per pod. Request and limit 1 CPU and 512 MiB. Use
GOMAXPROCS=1 and GOMEMLIMIT=320MiB. The Go limit is soft and excludes some
runtime allocations. Enforce the container limit and monitor actual usage.

| Shared control | Pilot value |
|---|---:|
| Simultaneous compilations | 1 |
| Resident publication hosts | 2 |
| Reserved guest linear memory | 128 MiB total |
| Active top-level invocations | 1 |
| Waiting invocations | 8 |
| Parallel targets per invocation | 2 |

The checked fixture uses 64 MiB per instance, four calls, 1 MiB of exchanged
data and a two-second invocation deadline. Queue time consumes that deadline.
One pooled instance per publication expires after 60 idle seconds, 30 minutes
of age or 10,000 uses. The worker queue is shared. Avoid another local queue.
One cleared isolated buffer up to 16 MiB may be retained outside reservations.

In three 12-second runs the guarded worker alternated two publications, rejected
a third before compilation and peaked at 202–213 MiB. This leaves headroom for
larger artifacts and memory growth. The fixture did not exhaust both linear
memory allowances. Limits are conservative pilot settings, not a universal
capacity guarantee. A large package or compiler can still exhaust the pod.

A slot remains occupied during REST waits. Scale horizontally first. For a
larger profile, measure real target waits and multiply the allowed target
parallelism by active invocations when sizing gateway quotas. Route only to
ready workers holding the exact revision. Treat overload as a bounded failure.
Never fall back to embedded execution. Reserve spare placement capacity for
rollouts and reclaim reservations only after draining. Track queue age, rejects,
resident publications, reserved bytes, cgroup memory, throttling and restarts.

Before release, exercise authenticated bidirectional RPC, actual REST steps,
revocation during waits, worker loss, tenant fairness, cold deployment churn
and sustained production-like arrivals. Verify ordinary traffic against the
deployment's latency budget. The isolation decision stands independently of
the capacity tuning.

## Reproduce

Use Docker with cgroup v2, Python 3, Go and the sibling vmcp-tools checkout.
From this directory, create a fresh workspace and run the following.

```sh
tmp=$(mktemp -d)
tools=$(cd ../../../vmcp-tools && pwd)
(cd "$tools" && go build -o "$tmp/cli" ./cmd/vmcp-tools)
"$tmp/cli" init "$tmp/example"
(cd "$tmp/example" && go mod edit -replace="github.com/bishoku/vmcp-tools=$tools" && go mod tidy && "$tmp/cli" build --compiler go --pooled)
./build-mixed.sh "$tmp/mixed.test"
./run-mixed.sh "$tmp/mixed.test" "$tmp/example/plugin.vmcp" "$tmp/results"
python3 summarize-mixed.py "$tmp/results"
```

The runner creates an internal network and disposable PostgreSQL container
with no published ports. Only run trusted fixtures. ROUNDS, REQUESTS, RATE,
HOSTS and WORKER_SECONDS override defaults. Keep worker duration longer than
the gateway run. The default matrix includes the original separate control
and the guarded follow-up.
