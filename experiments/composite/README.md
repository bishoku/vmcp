# Composite REST C0 experiment

This standalone module exercises an experimental Go WASI reactor with wazero.
There is no production route, database access, live HTTP, admin UI or plugin
installation here. Only run controlled test fixtures. See the
[product plan](../../COMPOSITE_REST_V3_PLAN.md) for the proposed security boundary.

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
with the race detector. Example tests skip without VMCP_C0_PACKAGE.

To measure without the race detector, build the example and run

```sh
tools=$(cd ../../../vmcp-tools && pwd)
(cd "$tools" && go build -o bin/vmcp-tools ./cmd/vmcp-tools)
(cd "$tools/cmd/vmcp-tools/template" && "$tools/bin/vmcp-tools" build)
export VMCP_C0_PACKAGE="$tools/cmd/vmcp-tools/template/plugin.vmcp"
VMCP_C0_SAMPLE=1 go test -count=1 -v -run TestSample -bench Overview -cpu 1,4 .
```

## Experimental contract

The JSON envelope holds a manifest and base64 reactor. C0 supports one handler,
logical dependency names and ABI identifier `c0`. The host checks the declaration
before dispatch. Its target callback must also enforce actual permissions in a
real deployment. The manifest cannot confer authority. Full schemas, multiple
tools, caller context and typed public failures are outside this experiment.

A host compiles once for a fixed set of limits. Each invocation gets a fresh
anonymous instance, calls `_initialize`, then `run`. The only application import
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

## Decision still open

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
