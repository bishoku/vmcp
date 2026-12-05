# Invocation preparation and snapshot reads

The reference is `7501261`. Measurements use local PostgreSQL 17 and an
Apple M5 Max. Snapshot refresh, foreground SQL and in-process work have
different units and should be tracked separately.

## Snapshot SELECTs

The ownership integration fixture counts SELECT statements through pgx
during a second load of the same database. Connection setup and transaction
control are excluded. The reference run used the old snapshot loader and
ownership filter with the same counter.

| Fixture | Before | After |
|---|---:|---:|
| Empty installation | 14 | 13 |
| Team-owned upstream with an approved tool grant | 16 | 13 |

The existing upstream and virtual server queries now include the current
owners. A left join on the grant primary key supplies the decision for the
exact published operation. No per-tool lookup is needed. The test limits
the empty fixture to 13 SELECTs and requires the same count with ownership.
These counts do not measure join cost on a large catalog.

## Foreground SQL

The existing tool budget fixture uses an agent key, a warm connection,
a fixed snapshot and no external approval or delivery. REST counts include
strict audit persistence. Relax counts exclude its asynchronous writer.

| Profile | Session | Stateless |
|---|---:|---:|
| Relax, with or without payloads | 1 | 0 |
| Strict, metadata | 3 | 2 |
| Strict, request and response capture at both boundaries | 5 | 4 |

The fixture also checks MCP, failed REST responses and pool acquisitions.
Refreshes, new connections, JWT revocation checks and approval reservations
can have separate costs. Snapshot SELECTs above are outside these budgets.

## Local preparation costs

Medians of five runs with a 400 ms benchmark target. Bytes are allocated
per operation. Small timing differences can vary with the host.

| Operation | Before µs | After µs | Before bytes | After bytes | Allocations before / after |
|---|---:|---:|---:|---:|---:|
| Reuse unchanged REST definition, 100 operations | 49.51 | 4.49 | 117861 | 12288 | 111 / 1 |
| Preview a 64 KiB JSON value | 161.22 | 139.20 | 708227 | 555560 | 83 / 66 |
| Prepare the same request for dispatch | 153.20 | 141.15 | 559512 | 557533 | 103 / 90 |
| Prepare strict admission with tenant provenance | 2.69 | 2.53 | 1348 | 1155 | 26 / 24 |

The reuse timer starts after decryption and ends before fingerprinting.
For the reference the original decode, hash, reuse and OAuth block was
extracted unchanged into a helper. Preview and dispatch include validation.
Dispatch stops at the guard before network I/O. Admission uses an in-memory
sink. These results cannot predict end-to-end latency or throughput.

A separate same-build comparison of inherited invocation rules measured
48.79 ns and three allocations for merging rules, versus 15.38 ns and zero
allocations for looking up a prepared plan. Preparation and retained plan
memory move to the snapshot. The lookup caches no user decisions.

## Reproduction

Run from `core`. Integration tests require the repository's disposable
test services. The benchmarks run without a database.

```sh
go test -run '^$' -bench 'Benchmark(RESTPreparation|AuditAdmissionPreparation|UnchangedREST|InvocationPolicy)' -benchmem -benchtime=400ms -count=5 ./internal/{restapi,audit,store,invocation}
go test -race -count=1 -v -run '^TestOwnershipIsolationApprovalAndRevocation$' ./internal/store
go test -race -count=5 -v -run '^TestToolCallSQLBudget$' ./internal/e2e
```
