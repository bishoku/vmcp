# Audit reference workload

See [Phase 4 audit reads and concurrent write costs](PHASE4.md).

See the [strict comparison and PostgreSQL execution counts](PHASE3_COMPARISON.md).

See [Phase 3 hot path and overload results](PHASE3.md). The benchmark defaults to strict for historical comparisons. The product defaults to relax.

See the [Phase 2 journal comparison](JOURNAL.md) and the [Phase 3 column and workload measurements](COLUMNS.md) for the v3 results.

Run from the repository root with Docker, Bash and the Go version in core/go.mod.

```sh
scripts/benchmark-audit.sh
VMCP_AUDIT_BENCH_MODE=relax scripts/benchmark-audit.sh '^(session|stateless|fixed|large-random-fixed)$'
VMCP_AUDIT_BENCH_SECONDS=20 scripts/benchmark-audit.sh '^fixed$'
scripts/benchmark-audit.sh '^(session|stateless)(-capture)?$'
```

The runner starts a disposable PostgreSQL 17 cluster on loopback with synthetic
credentials, two CPUs, 2 GiB and fsync enabled. Allow space for WAL and captured
payloads, especially on longer runs. Each selected profile gets a fresh migrated
database. Duration is 1–120 seconds per profile, default 3. The printed temporary
directory retains environment.txt, run.log and results.jsonl even on test failure.
Check the exit status. CI exercises both session evidence paths without timing
thresholds. The existing SQL budget test remains independent.

One in-process virtual gateway serves real HTTP tools/call requests against a
loopback REST fixture with a pinned snapshot, one agent key per worker and a
64-connection request pool. Initialization and one warmup per client precede
measurement. Metadata remains enabled throughout. Capture enables both directions
at both scopes with a 1 MiB limit. The response field is 16 bytes except for
the large profiles (128 KiB, eight workers, capture enabled). Large repeats ASCII. Large-random uses base64 random bytes and large-random-fixed schedules that workload at 100 calls/s. It appears in
both structured and text output. This is a synthetic content distribution.

Single-worker profiles use sessions unless named stateless. Concurrent profiles
use 64 session workers. These closed loops wait for each response. Delayed adds
2 ms per client database socket write, including connection setup. It approximates
sensitivity to network costs. Fixed schedules 1,200 arrivals/s with capture,
64 session workers and 128 waiting slots. Latency starts at scheduled arrival
and throughput includes completion of scheduled calls. Relax measures the subsequent journal drain separately in DrainMS. SQL and storage include that drain. AuditDropped counts lost events and fails the run. QueueMeanMS measures strict wait before batch execution. An overflow counts as a drop and fails the run.

## Checking metadata under overload

```sh
VMCP_AUDIT_BENCH_MODE=relax VMCP_AUDIT_ALLOW_OMISSIONS=1 VMCP_AUDIT_BENCH_SECONDS=20 scripts/benchmark-audit.sh '^large-random$'
```

By default any omission fails the run. The explicit switch accepts only
marked relax omissions with zero stored bytes and no payload row. Missing
metadata, missing unmarked bodies, unexpected strict omissions and counter
mismatches still fail. PayloadsCaptured and PayloadsOmitted include warmups.
Evidence verifies lifecycle and storage consistency. FullCapture also requires
zero omissions. AuditDropped counts whole events lost.

## Reading the output

- Percentiles use nearest ranks over verified successful responses. Errors,
  drops, dispatch count mismatches and incomplete evidence fail the test.
  After timing, check every request including warmups for a complete virtual
  pair, linked upstream pair when enabled, access context and expected encrypted
  payload presence. The [safety gates](../../maintainer/V3_AUDIT_BASELINE.md)
  cover additional requirements such as decryption, denial and crash recovery.
- SQL counts pgx query and individual batch callbacks on the request pool.
  Writes counts socket writes. Neither measures network round trips, physical
  commits or trigger work. Loads counts session loads. AcquireMS sums time
  acquiring connections across workers, including successful immediate acquires.
- WALBytes measures cluster-wide insert LSN growth including unrelated background
  activity. TableBytes and IndexBytes are allocation deltas for events, access
  contexts (when physically stored), domains and payloads. Table size includes TOAST. Page reuse, initial
  allocation and checkpoints affect per-call estimates.
- Keep raw totals. Divide by Success only for error-free comparisons. Repeat
  with matching hardware, image, settings and load. This fixture excludes live
  refresh, brokers, approval, competing tenants and real remote network effects.

## Reference on e492bec

One run on Darwin arm64, Go 1.27.4 and PostgreSQL 17.11. The matrix used three
seconds per profile. The final row repeats fixed on a fresh cluster for 20 seconds.
Times are milliseconds. SQL, pool acquisitions, WAL bytes and combined allocated
bytes are per successful call. These observations are unsuitable as production SLOs.

| Profile | Calls | Calls/s | p50 | p95 | p99 | SQL | Pool | WAL | Allocated |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| session | 915 | 305 | 2.93 | 4.64 | 5.58 | 13.00 | 3.00 | 3740 | 2211 |
| session-capture | 388 | 129 | 7.56 | 10.11 | 11.97 | 31.00 | 5.00 | 9939 | 5975 |
| stateless | 981 | 327 | 2.78 | 4.25 | 5.23 | 12.00 | 2.00 | 3736 | 2205 |
| stateless-capture | 406 | 135 | 7.29 | 9.25 | 10.55 | 30.00 | 4.00 | 9963 | 5993 |
| concurrent | 13312 | 4426 | 14.09 | 17.69 | 22.04 | 1.38 | 1.06 | 3594 | 2116 |
| concurrent-capture | 6210 | 2056 | 30.79 | 34.98 | 43.15 | 1.88 | 1.13 | 9425 | 5717 |
| large | 496 | 163 | 47.50 | 67.40 | 76.78 | 8.87 | 2.11 | 430398 | 415579 |
| delayed | 95 | 31 | 31.77 | 33.37 | 40.22 | 13.00 | 3.00 | 3436 | 1983 |
| delayed-capture | 39 | 13 | 77.17 | 81.70 | 85.01 | 31.00 | 5.00 | 9208 | 5881 |
| fixed | 3600 | 1192 | 18.36 | 25.43 | 30.18 | 3.43 | 1.35 | 9402 | 5618 |
| fixed (20 s) | 24000 | 1199 | 19.10 | 25.63 | 34.02 | 3.32 | 1.33 | 9451 | 5678 |

All runs had zero errors and drops and passed evidence checks. In the longer
fixed run the pool recorded 31,957 acquisitions taking 27 ms in aggregate.
The client made 64,224 socket writes. The measured pool acquisition time alone
cannot explain the observed latency. Compare batch formation, network waits and
commit duration next. Large responses generated about 430 KB of WAL per call,
so include bytes when setting queue and retention limits.
