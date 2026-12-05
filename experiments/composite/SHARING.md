# Worker code sharing and compiler comparison

The worker now retains one wazero runtime and compiled module per compatible
binary while publications reference it. TinyGo is the default CLI compiler for both modes.
Use `--compiler go` to reproduce the standard Go measurements.

## Ownership

- On publication open, validate the manifest, source declaration and limits
  even on a cache hit. Hash the actual WASM bytes with SHA-256. The module
  key also includes the linear memory ceiling because it configures the
  runtime. ABI, imports, engine and cancellation settings are fixed in C0.
  Partition by any new runtime settings before allowing them to vary.
- Compilation is serialized. Concurrent misses recheck after acquiring the
  compiler slot. Hits can proceed while an unrelated module compiles. No
  digest calculation, cache lookup or SQL is added to individual invocations.
- Only compiled code and the compatible runtime are shared. Each publication
  keeps its own allowed dependencies, reservations, cancellation, pool and
  guest instances. Each invocation supplies its own host callback and budgets.
  The binary hash grants no access. Package identity and approval remain
  separate, including when two manifests reference identical WASM bytes.
- Closing a publication cancels and drains its work, retires its reactors
  and drops one reference. The last close removes the entry and closes the
  runtime. There is no persistent cache or transfer between worker processes.
  Standalone hosts remain available as experimental controls.
- [Regression tests](sharing_test.go) cover simultaneous opens, separate guest
  state, a trap, independent closure, validation on hits, dependency restrictions,
  memory ceilings and different binaries under identical package labels.

## Results

Same customer overview source and SDK, four in-memory targets. The standard
CLI build used Go 1.27.2 with segment coalescing. The experimental build used
[TinyGo](https://tinygo.org/docs/guides/webassembly/wasi/) 0.45.0 with
Binaryen 134.a, WASI reactor mode and debug information disabled. No SDK
source changes were needed for this example.

| Artifact | Go | TinyGo |
|---|---:|---:|
| WASM bytes | 4,893,177 | 1,018,975 |
| Complete JSON package bytes | 6,524,403 | 1,358,803 |

The package shrank by 79%. These are distribution sizes. The following
measurements include native code, guest instances, runtime and container
overhead. They do not isolate the size of the native machine code.

Linux arm64, wazero 1.12.0, 2 CPUs, 512 MiB, GOMEMLIMIT 320 MiB. Medians
of [three fresh containers per configuration](sharing-samples.csv). Seven publications each retain
one warm pooled instance. The control uses seven independent worker caches
inside one process. The shared case uses one cache. The test raises host
and reservation ceilings temporarily. It does not change pilot defaults.

| Build | Share | First open ms | Second open ms | Seven opens ms | Resident MiB | Peak MiB |
|---|---|---:|---:|---:|---:|---:|
| Go | No | 735 | 741 | 5,078 | 314 | 354 |
| Go | Yes | 699 | 3.61 | 720 | 124 | 126 |
| TinyGo | No | 332 | 297 | 2,127 | 135 | 175 |
| TinyGo | Yes | 328 | 0.90 | 334 | 66 | 86 |

Open times include hashing, compilation on misses, instance creation and
one verified invocation. Package decoding and forced GC between opens are
outside the timers. Memory is cgroup current and cumulative peak through the
seventh warm publication. After closing six publications, the surviving
reactor completed 10,000 additional calls in every run. Shared Go averaged
160 µs per warm call and shared TinyGo 162 µs. The major pooled gains are
startup and residency.

For isolated execution on Apple M5 Max, darwin/arm64, GOMAXPROCS=1, medians
of three 500-call runs with cleared backing storage were 1.176 ms and
290,270 allocated Go bytes per call for Go, versus 0.324 ms and 185,473
bytes for TinyGo. Do not compare absolute timings across platforms.

Retain the two-publication pilot limit and per-instance reservations until
testing distinct artifacts, large payloads and real dependencies. Identical
artifacts are the best case. Use the compiled mock runner during development. Check
compatibility, JSON behavior, dependency build tags, long-lived GC and failure
handling on representative plugins. A toolchain change creates new artifact
bytes and requires the normal version and publication checks.

## Repeat

Use the sibling tools checkout with both compilers and wasm-opt on PATH.
Run from this directory with Docker and cgroup v2.

```sh
tmp=$(mktemp -d)
tools=$(cd ../../../vmcp-tools && pwd)
(cd "$tools" && go build -o "$tmp/cli" ./cmd/vmcp-tools)
"$tmp/cli" init "$tmp/example"
(
  cd "$tmp/example"
  go mod edit -replace="github.com/bishoku/vmcp-tools=$tools"
  go mod tidy
  for compiler in go tinygo; do
    "$tmp/cli" build --compiler "$compiler" --pooled
    mv plugin.vmcp "$tmp/$compiler.vmcp"
  done
)
VMCP_TEST_TINYGO=1 ./verify.sh "$tools"
./build-mixed.sh "$tmp/share.test"
./run-sharing.sh "$tmp/share.test" "$tmp/go.vmcp" "$tmp/tinygo.vmcp" "$tmp/results"
for compiler in go tinygo; do
  VMCP_C0_PACKAGE="$tmp/$compiler.vmcp" go test -run '^$' -bench Lifecycle/cleared -cpu 1 -benchtime 500x -count 3 .
done
```
