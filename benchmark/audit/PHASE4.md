# Phase 4 audit reads

The reference is `7b7e682`. PostgreSQL 17.11 runs in a local container with
two CPUs and 2 GiB. Each run starts with an empty v3 database. The synthetic
journal has four records per request, one consumer domain per record, 40
records per conversation group and one tenant-wide reader. A page holds ten
items. The cursor starts halfway through the journal. Request and operation
lookups target the oldest request, including its upstream child.

Times are **p95 / p99 in milliseconds** across 100 sequential store reads
after one warmup. They include row decoding and historical access for event
pages. HTTP, policy loading, response redaction and rendering are outside
this timer. Plans are collected separately. These are local observations.
The reference overlapped some development tests. Short tails are noisy.

| Query | Phase 3, 100k | Phase 4, 100k | Phase 4, 1M |
|---|---:|---:|---:|
| Latest events | 12.15 / 12.86 | 0.73 / 1.53 | 0.78 / 1.68 |
| Event cursor | 10.41 / 11.06 | 0.47 / 1.12 | 0.52 / 1.10 |
| Request ID | 1.61 / 2.04 | 0.39 / 1.24 | 0.37 / 1.09 |
| Linked operation | 55.35 / 58.57 | 0.56 / 1.04 | 0.55 / 1.14 |
| Virtual activity | 37.67 / 38.13 | 0.57 / 1.39 | 0.60 / 1.03 |
| Conversation groups | 439.93 / 517.98 | 2.10 / 2.31 | 2.21 / 2.36 |
| Group cursor | 390.03 / 429.70 | 2.72 / 3.21 | 2.64 / 3.34 |
| Concurrent single-event writer | 2.44 / 6.69 | 0.95 / 1.68 | 1.14 / 2.95 |

The last row is a separate mixed test. One reader continuously loads the
first conversation page while the writer persists 1,000 resource admissions,
one per 5 ms tick when able. Slow writes can coalesce ticks. This measures
single-event commit latency, with no gateway or queue. Completed reader pages
in column order were 14, 2397, 2257. Total audit event index bytes after seeding were
46,645,248, 46,604,288, 463,151,104. UUID placement and page splits vary.

## Query decisions

* An event page now includes immutable historical domains in the same snapshot.
  The API still checks the central policy for metadata, identities, details
  and payload separately. Internal access data is excluded from JSON. The
  endpoint never loads ciphertext for the list. Reader SQL falls from two
  statements to one for nonempty event pages. Group pages still use one.
  The separate control API budget fixture measured nine to eight commands
  on the warmed event endpoint and eight on both group implementations.
  This includes common request work and transaction commands. These numbers
  apply to the admin API. Tool dispatch gains no queries.
* The reference plan hashed 100,000 domain rows to return the first page.
  The new resource predicate checks all consumer and target grants together
  by event ID. No relevant domains denies resource access. A missing field
  cannot count as a matching grant. Provider domains
  cannot authorize a consumer read.
* The existing unique lifecycle index stays intact. A complementary partial
  index holds only non-lifecycle facts with an operation ID. Admission and
  outcome inserts evaluate its predicate but add no entries. The fixture
  contains only lifecycle rows, so its size does not predict storage for a
  mutation-heavy installation. Disjoint query branches let PostgreSQL use
  both indexes. Recursive traversal follows the parent index and looks up
  the resulting events by ID. Activity probes use correlated parent lookups.
  Tenant checks cover ancestors, recursive edges and completion detection,
  including legacy rows.
* Group pagination selects the latest **visible matching** ID for each group
  before summarizing just the requested groups and one lookahead. Older rows
  of a previously returned group cannot move it onto the next page. Counts
  and identity checks cover all matching rows regardless of cursor. The
  planner can reuse the latest ID for repeated groups. This remains a live
  view across requests, with no cross-page snapshot guarantee.

The index change is in the initial v3 SQL. Earlier development databases retain the
lifecycle index alone. Correlated activity lookups can be expensive there.
Use a fresh database to evaluate this build. Preserve existing evidence.

The conversation query keeps the latest visible ID lookup independent of
the candidate ID so PostgreSQL can memoize it per group. Every candidate is
itself visible, hence its group maximum is at least its ID. Checking that
there is no higher ID selects exactly the heads. In local plans this avoided
a low equality selectivity estimate and compilation of 90 JIT functions.
With the earlier index candidate, the equality variant measured 29.15 ms p95 on the million-row first
page. No server-wide planner setting changed.

## Write cost

Three pairs use the strict `fixed` workload for 15 seconds at 1,200 scheduled
calls/s with capture enabled. The middle pair reverses order. Counts are totals. Latencies and sizes
are medians of the three runs. WAL and index growth are per completed call.
See the [workload definitions](README.md). To repeat each run, use
`VMCP_AUDIT_BENCH_SECONDS=15 scripts/benchmark-audit.sh '^fixed$'` from the repository root.

| Build | Completed | Unsent | p95 ms | p99 ms | WAL bytes | Index bytes |
|---|---:|---:|---:|---:|---:|---:|
| Phase 3 | 54000 | 0 | 12.34 | 27.15 | 8302.03 | 2113.54 |
| Phase 4 | 54000 | 0 | 10.08 | 16.84 | 8316.69 | 2105.34 |

Both final builds met the scheduled rate with intact evidence. Median WAL
per call rose by about 0.18%. An unsent job means the generator could not
enqueue a scheduled call, which fails the fixed-rate acceptance check.
Local timing varied substantially. Do not infer sustained capacity or a
causal latency improvement from these samples.

### Rejected wider index

The first candidate replaced the lifecycle index with a three-key unique
index for all operation facts. It added about 2.4% to total event index size
in the 100k fixture. In three fixed pairs the reference missed 89 offers and
the candidate missed 248. Median p99 was 76.82 and 195.63 ms respectively.
An earlier candidate run also missed 112 offers. All dispatched calls had
intact evidence. We chose the complementary index to preserve the existing
lifecycle keys, uniqueness and stage probes without widening each tool write.

## Reproduction

Set `VMCP_TEST_DATABASE_URL` to a disposable PostgreSQL administrator endpoint
with database creation rights. From `core` run

```sh
export VMCP_AUDIT_READ_BENCH=1
go test -tags auditbench -count=1 -timeout 15m -v -run '^TestAuditReadLoad$' ./internal/store
VMCP_AUDIT_READ_ROWS=1000000 go test -tags auditbench -count=1 -timeout 15m -v -run '^TestAuditReadLoad$' ./internal/store
```

For the reference copy only `internal/store/audit_read_bench_test.go` into
the Phase 3 checkout and set `VMCP_AUDIT_READ_BASELINE=1` there to include
the separate access query. The test prints the main query plan with actual
rows and buffers. The control API budget test uses the `sqlbudget` tag and
requires PostgreSQL with `pg_stat_statements` preloaded.

## Uneven access and conversation sizes

The follow-up compares `10f4e6e` with the revised reader on the same local
PostgreSQL configuration. Only the oldest 18 of 99,998 events belong to the
rare team. One conversation has 50,000 events. Two early admissions lack
outcomes. Each number is the median of five timed calls after one warmup,
in milliseconds. The fixture checks results and prints plans separately.

| Query | Before | After |
|---|---:|---:|
| Rare team events | 95.23 | 4.51 |
| Common team events | 0.47 | 0.51 |
| Rare team groups | 94.50 | 5.25 |
| First groups including long conversation | 171.09 | 109.92 |
| Exact long conversation | 482.69 | 60.88 |
| First minute cutoff | 0.64 | 0.56 |
| Incomplete admissions | 155.93 | 149.09 |

A native UUID match lets PostgreSQL start with the small set of relevant
domains. A second predicate rejects any uncovered consumer or target.
Tenant grants still require a valid access class and the corresponding
domain presence. Exact conversation lookup chooses the newest visible
head before applying the cursor and aggregates only its group. Each page
still takes one statement. No index or write change was needed.

Treat small differences as noise. Incomplete scans and long summaries
remain expensive. Allowing a full domain hash for incomplete searches
took 189 ms in one trial, so the reader retains correlated checks.
Repeat on production distributions before setting latency targets.

Run from `core` with the disposable database above. To reproduce the
comparison copy just the benchmark file to the reference checkout.
Leave `VMCP_AUDIT_READ_BASELINE` unset for both runs.

```sh
VMCP_AUDIT_READ_BENCH=1 go test -tags auditbench -count=1 -v -run '^TestAuditReadSkew$' ./internal/store
```

### Uniform fixture rerun after the access changes

All seven page queries used one statement per call at both sizes. These
are p95 / p99 milliseconds using the original 100-sample protocol.

| Query | 100k | 1M |
|---|---:|---:|
| Latest events | 0.67 / 1.23 | 1.18 / 1.45 |
| Event cursor | 0.52 / 1.05 | 0.69 / 1.67 |
| Request ID | 0.44 / 1.14 | 0.49 / 1.49 |
| Linked operation | 0.60 / 1.51 | 0.64 / 1.24 |
| Virtual activity | 0.98 / 1.55 | 0.70 / 0.99 |
| Conversation groups | 1.95 / 2.75 | 1.94 / 2.70 |
| Group cursor | 1.79 / 2.12 | 1.68 / 2.02 |
| Concurrent single-event writer | 0.96 / 1.21 | 1.36 / 2.92 |

Some tails rose, including latest-page p95 and concurrent write p95 at
one million events. Repeat under sustained load on the deployment hardware.
