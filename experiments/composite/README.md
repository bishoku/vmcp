# Composite REST C0 experiment

**Runtime decision.** Run wazero in a dedicated worker pod for both modes.
See the [mixed gateway measurements and worker limits](MIXED_LOAD.md).
See [compiled code sharing and TinyGo](SHARING.md) for the current worker cache and compiler comparison. The earlier samples below document how the decision evolved.

This standalone module exercises an experimental Go WASI reactor with wazero.
There is no production route, database access, live HTTP, admin UI or plugin
installation here. Only run controlled test fixtures. See the
[product plan](../../COMPOSITE_REST_V3_PLAN.md) for the proposed security boundary.

The current c1 fixture exports both overview and account. Set SelectedTool on
each host publication. Compatible publications share compiled code while each
keeps its own entry point, dependency allowlist and optional instance pool.
The earlier c0 measurements used a single run export.

## Reproduce

Use Go 1.27.2 and a checkout of the SDK/CLI development branch in
[vmcp-tools](https://github.com/bishoku/vmcp-tools). From this directory run

```sh
go test ./...
go vet ./...
./verify.sh ../../../vmcp-tools
```

The standalone suite builds a hostile probe locally. The verification script
also checks the pinned contract copy, scaffolds an independent example,
runs its native tests, builds and validates its package, then runs host tests
with the race detector. Set `VMCP_TEST_TINYGO=1` with TinyGo and wasm-opt on PATH
to also exercise the default compiler and compiled mock scenarios. Example tests skip without VMCP_C0_PACKAGE.

To measure without the race detector, build the example and run

```sh
tools=$(cd ../../../vmcp-tools && pwd)
(cd "$tools" && go build -o bin/vmcp-tools ./cmd/vmcp-tools)
(cd "$tools/cmd/vmcp-tools/template" && "$tools/bin/vmcp-tools" build --compiler go --pooled)
export VMCP_C0_PACKAGE="$tools/cmd/vmcp-tools/template/plugin.vmcp"
VMCP_C0_SAMPLE=1 go test -count=1 -v -run TestSample -bench Overview -cpu 1,4 .
```

## Experimental contract

The JSON envelope holds a manifest and base64 reactor. C0 supports one handler,
logical dependency names and ABI identifier `c0`. The host checks the declaration
before dispatch. Its target callback must also enforce actual permissions in a
real deployment. The manifest cannot confer authority. Full schemas, multiple
tools, caller context and typed public failures are outside this experiment.

A host compiles once for a fixed set of limits. By default each invocation gets a fresh
anonymous instance. Each instance calls `_initialize` once and `run` per call. The only application import
is `vmcp_c0.exchange(op, inputPtr, inputLen, outputPtr, outputCapacity) -> i32`.
Offsets and lengths are unsigned 32-bit guest memory coordinates. The result is
the reply length or -1. All messages are JSON, bounded to 256 KiB each.

| Op | Request | Reply |
|---|---|---|
| 0 | Empty, once | Invocation input |
| 1 | Array of named calls with args | Results in request order |
| 2 | Final result, once | Empty |

The host owns parallelism and cancellation. It reserves the batch before starting
targets. A failed exchange poisons the invocation even if the guest tries to
return success. Only the guest thread touches linear memory. Mock targets must
honor context cancellation. No WASI directory, socket, environment or standard
stream is supplied by the application.

## First local measurements

Apple M5 Max, darwin/arm64, Go 1.27.2, wazero 1.12.0. Four in-memory target
calls, no network, authentication, audit or SQL. Each sample series excludes
one warm-up and times 100 invocations with a cached module and fresh instances.

| GOMAXPROCS | Host creation including compile | p50 | p95 | p99 |
|---:|---:|---:|---:|---:|
| 1 | 746 ms | 3.22 ms | 4.01 ms | 4.58 ms |
| 4 | 700 ms | 3.08 ms | 3.78 ms | 4.62 ms |

The separate parallel benchmark uses the same mock targets and batch scheduler.
The native reference passes the account JSON directly. Values below measure
elapsed time divided by completed operations. At four workers this is an inverse
throughput measure and cannot be read as individual request latency.

| Implementation | One worker | Four workers | Go allocation per operation |
|---|---:|---:|---:|
| Native reference | 2.03 µs | 1.45 µs | 2.3 KiB |
| Fresh WASM instance | 3.46 ms | 0.92 ms | 18.5 MiB |

Peak RSS was about 318 MiB for the entire standalone test binary across both
series and benchmarks. Allocation counts measure churn. Neither number gives
a per-tenant resident memory bound. Compile off the request path. Profile fresh
instance allocation and GC before choosing concurrency. Reusing mutable guest
instances would require independent evidence of complete state isolation.

## Questions after the initial sample

The loop probe stopped around its 500 ms deadline. Memory growth trapped with
a 32 MiB linear memory ceiling. A subsequent instance started clean. Tests also
cover undeclared calls, malformed exchanges, branch selection, ordered batch
results, cancellation and count, byte and parallel limits.

Linear memory limits exclude host allocations. A wall deadline cannot guarantee
a CPU quota or interrupt an arbitrary blocking host function. The import filter
and JSON parser are prototype checks. Before accepting administrator uploads,
test adversarial WASI waits, compilation exhaustion, malformed packages, host
response streaming limits, concurrent tenant fairness and mixed gateway traffic
on deployment hardware. Define acceptable overhead first. Compare a constrained
worker if in-process isolation or resource bounds are insufficient. Keep the
production feature disabled until those decisions and C1 authorization tests.

## Allocation and instance lifecycle follow-up

The original allocation profile attributed roughly 90% of sampled bytes to
linear memory creation and growth. Instantiating thousands of Go data segments
accounted for much of the remainder. We changed three independent things.

1. The host still creates a reactor per top-level invocation. It leases private
   backing storage through wazero's experimental allocator. After guest return
   and module close it clears the entire exposed prefix before offering storage
   to another invocation. Growth preserves the current invocation's bytes.
   Memory never shrinks. The process keeps at most four idle buffers of at most
   16 MiB each. This bounds idle retention only. Cold calls, bursts and larger
   modules can still allocate significantly more. Recheck lifecycle assumptions
   on runtime upgrades. Shared WASM memory is outside C0.
2. The CLI merges eligible disjoint active data segments at build time. The
   original Go example had 41,642 segments. The package grew from 5.95 to
   6.52 MB including the SDK change. Uploaded bytes are never rewritten.
3. The SDK serializes its scratch buffer, copies only the returned bytes and
   clears the reply. This removes a 256 KiB guest allocation per exchange.
   The old SDK trapped during the 500-call live reuse benchmark. The new one
   completed a separate 10,000-call serial run.

### Lifecycle comparison

Same machine and mock workload as above. Medians of three 500-call serial runs
after warm-up, GOMAXPROCS=1. Allocation is cumulative Go allocation per call.
The old package came from vmcp-tools commit 5634276.

| Package and lifecycle | Mean time per call | Bytes per call | Allocations |
|---|---:|---:|---:|
| Original, fresh | 2.983 ms | 19,423,823 | 49,245 |
| Original, fresh with cleared storage | 2.058 ms | 1,622,467 | 49,241 |
| Merged segments, previous SDK, cleared storage | 1.144 ms | 289,990 | 7,602 |
| Updated SDK and CLI, fresh without storage reuse | 1.340 ms | 7,818,499 | 7,605 |
| **Updated SDK and CLI, fresh with cleared storage** | **1.098 ms** | **290,030** | **7,605** |
| Updated SDK and CLI, same live reactor, test only | 0.141 ms | 30,216 | 145 |

The live result amortizes initialization and memory growth over the run.
At 10,000 calls it measured 0.143 ms and 9,675 B per call. This changes
semantics. TestLiveReuseCarriesState demonstrates that a second caller can
retrieve a previous input through guest globals even with serialized access
and a new host context. The same probe sees clean state with recycled storage.

A stateless SDK convention, cleanup hook or forced guest GC can help cooperative
authors. None can enforce erasure of plugin globals, reachable heap objects,
library caches, deferred work, mutable WASM globals or tables. A guest can
also bypass the SDK. A per-team pool still mixes callers and changing grants.
Even per-user pools need rules for revocation, stale state, memory growth,
traps, cancellation and eviction. The opt-in pool below accepts this residual risk.
A future alternative is a runtime-enforced pristine snapshot or a fresh worker
cloned from a clean template. Verify full guest and host state restoration,
including grown memory and pending work, before treating either as equivalent.

### Four-core scheduling and GC sample

Separate processes, GOMAXPROCS=4, 2,000 invocations after warm-up, one local
run per mode. RSS includes module compilation and process overhead. GC counts
cover the timed workload. A lightweight native mock runs on a 1 ms ticker.
Its latency measures execution after scheduling, excluding missed ticks.
There is no production gateway or network in this test.

| Mode | Calls/s | Guest p99 | GC cycles | GC pauses total | Peak RSS | Native mock p99 |
|---|---:|---:|---:|---:|---:|---:|
| Native mock alone | — | — | 0 | 0 | 77 MiB | 44 µs |
| Original, 4 workers | 1,064 | 5.31 ms | 852 | 69.5 ms | 196 MiB | 1.98 ms |
| Updated, 4 workers | 3,402 | 1.60 ms | 18 | 1.58 ms | 107 MiB | 1.27 ms |
| Updated, 2 workers | 1,647 | 1.71 ms | 30 | 1.97 ms | 92 MiB | 27 µs |

The optimized four-worker process used 3.03 user and 0.02 system CPU seconds
including startup, compared with 6.89 and 0.56 originally. Saturation still
delays unrelated work. Test a node-wide guest concurrency cap independently
of per-invocation REST parallelism. Repeat on deployment hardware with real
gateway traffic, steady arrivals, oversized guests and cancellation storms.
The short synthetic run does not establish production capacity or a safe quota.

To repeat, set VMCP_C0_PACKAGE as above. Use the original package for baseline
and the new package for the other modes. Building with --compiler go --raw today disables
segment merging but still uses the updated SDK.

```sh
go test -run '^$' -bench Lifecycle -cpu 1 -benchtime 500x -count 3 .
go test -c -o /tmp/vmcp-c0-load.test .
# Choose native, baseline, optimized or headroom. On macOS time -l reports RSS.
GOMAXPROCS=4 VMCP_C0_LOAD=optimized /usr/bin/time -l /tmp/vmcp-c0-load.test -test.run '^TestLoad$' -test.v
```

## Isolated and pooled host experiment

`New` always uses isolated execution, including for checked packages.
`NewPooled` requires explicit host options and the unsigned
`sourceCheck: go-stateless-c0` declaration from `vmcp-tools build --pooled`.
Anyone can forge this field. Trust in reviewed code is a prerequisite.
The stateful probe deliberately forges it to exercise reuse. A pool offers
no confidentiality boundary between callers of the same publication.

Allocate one Host per immutable publication and revision. The experiment
has no global live pool registry. The production snapshot owner must separate
tenants, servers, upstreams, tools, package versions, bindings, policies and
limit revisions, then close superseded hosts. The per-call target callback is
responsible for actual authorization. Never route unrelated publications to
the same Host. There is no production selection UI or persistence yet.

Pools start empty and allocate on demand. A slot stays exclusive through target
waits. MaxWaiting bounds queued work beyond MaxInstances. Overflow returns
ErrPoolBusy. The parent deadline includes queue time. Each call gets new host
state. A successful guest can return to the pool until its use, age or idle
limit. Idle timers reclaim storage without traffic. Lifetime controls reuse,
while the invocation deadline controls running work. Any failed call discards
its reactor. Closing rejects new work, cancels queued and active calls, closes
idle reactors and waits for active calls. Target callbacks must honor cancellation.
There is no automatic retry. The SDK expires saved context callbacks when the
handler returns. Guest globals and library state can persist.

### Concurrent comparison

Apple M5 Max, Go 1.27.2, GOMAXPROCS=4. Medians of three separate process runs
per row using the same checked package and four concurrent callers. Peak RSS
includes compilation. Allocation covers the timed process workload, including
the native sentinel. Measurements exclude initial warm-up. The delayed mock
sleeps 5 ms per target across three sequential stages, with two middle targets
running concurrently. No network, SQL, production authentication or audit.

| Mock | Mode | Calls/s | p50 ms | p99 ms | Allocated MiB | GC cycles | Peak RSS MiB |
|---|---|---:|---:|---:|---:|---:|---:|
| Immediate, 2,000 calls | isolated | 3,351 | 1.162 | 1.670 | 554.8 | 18 | 107 |
| Immediate | pooled, 4 slots | 25,677 | 0.148 | 0.269 | 59.3 | 2 | 130 |
| Immediate | pooled, 2 slots | 12,712 | 0.309 | 0.479 | 37.1 | 2 | 104 |
| Delayed, 400 calls | isolated | 237 | 16.799 | 17.598 | 114.9 | 3 | 107 |
| Delayed | pooled, 4 slots | 257 | 15.533 | 16.533 | 26.7 | 1 | 117 |
| Delayed | pooled, 2 slots | 129 | 30.907 | 31.627 | 20.2 | 1 | 97 |

Pooling trades retained memory and cross-call state for lower CPU and allocation
pressure. Size slots against in-flight work including target waits. Two slots
queued half the callers and almost doubled delayed latency. Short mock runs
cannot predict steady-state capacity. Measure many idle publications, churn,
revocations and mixed gateway traffic before production rollout.

To repeat after exporting VMCP_C0_PACKAGE above, run each combination three times.

```sh
go test -c -o /tmp/vmcp-c0-pool.test .
for delay in 0 1; do
  for mode in optimized pooled pooled2; do
    GOMAXPROCS=4 VMCP_C0_DELAY=$delay VMCP_C0_LOAD=$mode /usr/bin/time -l /tmp/vmcp-c0-pool.test -test.run '^TestLoad$' -test.v
  done
done
```

Here `optimized` selects isolated execution with cleared storage. The other
modes use four and two slots respectively. Replace the macOS time command
with the platform equivalent when measuring RSS elsewhere.
