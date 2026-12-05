# Phase 3 writer comparison

Use the [reference workload](README.md) in strict mode on both revisions.
The reference is the Phase 1 workload on fresh-install commit `7aa5564`.
The final design retains row triggers. Commit `6396134` contains the experimental statement triggers. PostgreSQL 17.11 ran locally
with two CPUs and 2 GiB. Each profile used a fresh database. The reference
and the retained row writer alternated. We then repeated the workload
with experimental statement triggers. Host noise and run order can affect short samples.

Cells show reference → final. Each value is the median of three 3-second
runs, with the observed range for p99. The last row is one longer run per
build at 1,200 calls/s. All 93 profile runs including the experimental
writer passed evidence checks without failures or drops. See the workload
guide for warmup, simulated socket delay and storage accounting.

| Profile | Calls/s | p95 ms | p99 ms | Client SQL/call |
|---|---:|---:|---:|---:|
| session | 297 → 726 | 4.68 → 2.28 | 5.78 (5.09–6.95) → 2.67 (2.64–3.29) | 13.00 → 3.00 |
| session-capture | 127 → 408 | 9.84 → 3.88 | 11.48 (10.41–19.70) → 5.06 (3.95–5.10) | 31.00 → 5.00 |
| stateless | 317 → 887 | 4.43 → 1.79 | 5.34 (5.04–5.44) → 2.41 (2.17–2.42) | 12.00 → 2.00 |
| stateless-capture | 135 → 416 | 9.22 → 3.72 | 10.58 (10.22–12.05) → 4.64 (3.48–6.16) | 30.00 → 4.00 |
| concurrent | 4019 → 5093 | 19.10 → 16.12 | 26.00 (21.22–31.28) → 19.06 (18.34–21.77) | 1.38 → 1.06 |
| concurrent-capture | 1844 → 2083 | 41.38 → 38.05 | 50.94 (47.26–51.89) → 48.02 (42.63–54.22) | 1.88 → 1.13 |
| large | 159 → 453 | 64.58 → 20.95 | 71.64 (69.54–75.64) → 22.92 (22.86–24.79) | 9.06 → 3.31 |
| delayed | 30 → 99 | 37.80 → 11.23 | 40.54 (37.12–46.52) → 13.56 (11.54–14.09) | 13.00 → 3.00 |
| delayed-capture | 13 → 57 | 87.80 → 20.22 | 88.46 (85.50–95.59) → 23.18 (21.81–23.69) | 31.00 → 5.00 |
| fixed | 1195 → 1199 | 27.24 → 9.57 | 32.29 (27.35–39.59) → 16.85 (10.70–22.98) | 3.32 → 2.19 |
| fixed 20s | 1199 → 1200 | 25.79 → 8.11 | 34.84 → 12.72 | 3.37 → 2.23 |

Pool time sums acquisition durations per successful call. WAL and relation
growth are bytes per successful call. Small runs include page allocation noise.

| Profile | Pool µs | WAL | Tables | Indexes |
|---|---:|---:|---:|---:|
| session | 0.21 → 0.28 | 3742 → 3180 | 1194 → 1034 | 1037 → 845 |
| session-capture | 0.27 → 0.45 | 9943 → 8579 | 3403 → 3030 | 2629 → 2139 |
| stateless | 0.25 → 0.22 | 3731 → 3138 | 1184 → 1031 | 1007 → 834 |
| stateless-capture | 0.26 → 0.44 | 9975 → 8604 | 3402 → 3028 | 2637 → 2173 |
| concurrent | 55.58 → 45.12 | 3593 → 2963 | 1133 → 1034 | 982 → 822 |
| concurrent-capture | 122.88 → 111.26 | 9401 → 8136 | 3199 → 3019 | 2460 → 2121 |
| large | 23.41 → 8.53 | 430424 → 8592 | 413175 → 3163 | 2493 → 2175 |
| delayed | 1.49 → 0.74 | 3439 → 3063 | 1820 → 1155 | 273 → 981 |
| delayed-capture | 2.57 → 1.25 | 9224 → 8388 | 5251 → 3373 | 723 → 2313 |
| fixed | 0.13 → 0.45 | 9395 → 8277 | 3206 → 2970 | 2403 → 2078 |
| fixed 20s | 0.46 → 1.09 | 9480 → 8346 | 3196 → 2966 | 2509 → 2169 |

To repeat, run the following from each checkout with a separate fresh database
per profile as provided by the script. Repeat the first command three times.

```sh
VMCP_AUDIT_BENCH_SECONDS=3 scripts/benchmark-audit.sh '^(session|session-capture|stateless|stateless-capture|concurrent|concurrent-capture|large|delayed|delayed-capture|fixed)$'
VMCP_AUDIT_BENCH_SECONDS=20 scripts/benchmark-audit.sh '^fixed$'
```

## Effect of switching validation triggers

The retained writer includes fault isolation and the strict
byte target. The following comparison isolates the trigger change more
closely. The runs were sequential and do not establish a latency guarantee.

| Profile | Calls/s before → after | p99 ms before → after |
|---|---:|---:|
| session | 726 → 758 | 2.67 (2.64–3.29) → 2.57 (2.55–2.65) |
| session-capture | 408 → 419 | 5.06 (3.95–5.10) → 4.17 (3.98–4.25) |
| stateless | 887 → 966 | 2.41 (2.17–2.42) → 2.28 (2.17–2.46) |
| stateless-capture | 416 → 510 | 4.64 (3.48–6.16) → 3.27 (3.18–3.29) |
| concurrent | 5093 → 5361 | 19.06 (18.34–21.77) → 18.51 (16.82–22.46) |
| concurrent-capture | 2083 → 2212 | 48.02 (42.63–54.22) → 40.72 (39.00–40.96) |
| large | 453 → 456 | 22.92 (22.86–24.79) → 23.41 (23.24–23.55) |
| delayed | 99 → 98 | 13.56 (11.54–14.09) → 12.58 (12.20–15.44) |
| delayed-capture | 57 → 58 | 23.18 (21.81–23.69) → 20.52 (19.21–24.05) |
| fixed | 1199 → 1199 | 16.85 (10.70–22.98) → 17.52 (12.24–50.13) |
| fixed 20s | 1200 → 1200 | 12.72 → 25.56 |

## Fixed-load follow-up

The single 20-second comparison improved against Phase 1 but p99 rose from
12.72 to 25.56 ms against the retained row writer. We repeated `fixed` at
1,200 calls/s for 15 seconds per run, keeping the writer code constant. For
the row variant use the migration from `df1f318` in an isolated checkout
of `6396134`. The older validation error code does not affect successful writes.
Run row first in pairs 1 and 3 and statement first in pair 2. All six runs
completed 18,000 calls each with intact evidence. Times below are milliseconds.
Queue mean measures writer wait before dequeue.

| Pair | Row p95 | Row p99 | Row queue mean | Statement p95 | Statement p99 | Statement queue mean |
|---|---:|---:|---:|---:|---:|---:|
| 1 | 12.84 | 20.86 | 0.69 | 17.55 | 53.72 | 0.80 |
| 2 | 11.00 | 26.93 | 0.66 | 11.49 | 29.12 | 0.68 |
| 3 | 8.72 | 12.25 | 0.58 | 8.80 | 14.09 | 0.57 |
| Median | 11.00 | 20.86 | 0.66 | 11.49 | 29.12 | 0.68 |

Statement p99 was higher in all three pairs. The median rose from 20.86
to 29.12 ms. The small change in mean queue time cannot explain the tail
by itself. We therefore extended the comparison. The statement triggers reduce measured nested
executions. Do not assume a proportional latency improvement. Repeat with
sustained traffic and per-interval queue, database I/O and commit timings
on deployment hardware before setting a production latency target.

### Longer comparison and decision

We ran two more pairs at 1,200 scheduled calls/s for 60 seconds, reversing
order in the second pair. Times are milliseconds. The final row below failed
the load generator acceptance check and is included for transparency.

| Pair | Trigger | Completed | Unsent | p95 | p99 | Queue mean | SQL/call |
|---|---|---:|---:|---:|---:|---:|---:|
| 1 | Row | 72000 | 0 | 11.52 | 28.91 | 0.66 | 2.13 |
| 1 | Statement | 72000 | 0 | 47.90 | 98.14 | 1.59 | 1.86 |
| 2 | Statement | 72000 | 0 | 11.72 | 40.22 | 0.70 | 2.09 |
| 2 | Row | 71992 | 8 | 14.19 | 40.19 | 0.75 | 2.03 |

Eight scheduled jobs could not enter the generator queue. Every dispatched
call succeeded and passed evidence checks in all four runs. With this much
variation we cannot attribute individual spikes to trigger execution or
claim sustained capacity. We retained row validation. The alternative adds
transition tables and changes validation of skipped inserts without a reliable
latency benefit. It remains reproducible from the experimental commit.

A separate 60-second repeat on the retained implementation passed. All
72,000 calls completed, p95 was 9.57 ms and p99 was 20.09 ms. The writer
averaged 0.63 ms in queue. Total client SQL averaged 2.12 statements/call
including session work. All 288,256 expected payloads including warmup
were present. This repeat does not erase the missed offers above.

## PostgreSQL work

Measure separately on a disposable, idle PostgreSQL 17 instance started with
`-c shared_preload_libraries=pg_stat_statements`. Set `VMCP_TEST_DATABASE_URL`
to its administrative connection. From `core` run

```sh
VMCP_AUDIT_SERVER_STATS=1 go test -tags auditbench -count=3 -v -run '^TestJournalServerWork$' ./internal/audit
```

The test warms each shape with one resource domain per event and no payload.
It tracks nested SQL and function calls on one connection, filters by test
database and subtracts the two observer transactions. No shared stats reset
is needed. Both shapes use one outer SQL statement and one commit.

| Fresh events | Nested statements retained → experimental | Tenant checks (trigger calls) | Domain checks (trigger calls) |
|---:|---:|---:|---:|
| 1 | 6 → 6 | 1 → 1 | 1 → 1 |
| 64 | 321 → 132 | 64 → 1 | 64 → 1 |

Run the test at each revision to obtain its respective column.
Both variants validate inserted rows before commit. Historical ownership
uses the recorded epoch, including closed epochs and nullable ownership.
A mismatch rolls back the entire append. Existing IDs require digest verification
in the writer. Foreign keys and index work still scale with rows. Nested counts
exclude some engine work and cannot be interpreted as network trips or CPU time.

## Relax verification on the retained writer

At 1,200 scheduled calls/s for ten seconds, all 12,000 completed at p99
2.00 ms. All 48,256 payloads including warmup were retained. Under random
128 KiB load, 5,443 calls completed at p99 21.23 ms. All 21,804 metadata
records including warmup survived. The writer stored 16,224 payloads and
marked 5,580 omissions. The evidence checks matched the omission counter
and verified the absence of payload rows for those events. Both runs drained
in about one second. The same flags and profiles were used below.

## Relax verification during the experiment

With the experimental statement triggers, we ran `fixed` and `large-random` for ten seconds with
`VMCP_AUDIT_BENCH_MODE=relax` and `VMCP_AUDIT_ALLOW_OMISSIONS=1`. The fixed run
completed 12,000 calls at p99 1.94 ms and retained all 48,256 payloads including
warmup. The random 128 KiB run completed 5,576 calls at p99 20.12 ms. All
22,336 metadata records survived, with 16,088 payloads stored and 6,248 marked
`omitted_overload`. Both queues drained in about a second. Longer outages or
process loss can still lose events. The client SQL totals include background work.

The large strict profile uses compressible data. Its WAL reduction cannot be
extrapolated to the random workload. The delayed profiles have few samples
and index growth per call rose. Pool acquisition also rose on some profiles.
