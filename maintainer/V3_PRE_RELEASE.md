# v3 pre-release review

Feature freeze remains in effect during R6. Track decisions in
[#182](https://github.com/bishoku/vmcp/issues/182). The SDK has shipped.
Gateway merge and publication still require separate approvals.

## R6 release checklist

- [x] Publish [vmcp-tools v1.0.0](https://github.com/bishoku/vmcp-tools/releases/tag/v1.0.0)
  from [verified main](https://github.com/bishoku/vmcp-tools/actions/runs/47626417641).
  Gateway CI pins the tagged commit `849b1bec218e7a80c482f171a3be028c0aca8a10`.
  A fresh public Go module cache with checksum verification resolved v1.0.0
  without a local replacement. The generated project passed native tests,
  checks, TinyGo build, package validation and all three mock scenarios
  before and after packaging. Coordinate any shared source header changes
  with a future SDK revision to preserve byte-for-byte comparison.
- [x] Set the management OpenAPI version and chart to 3.0.0, regenerate
  embedded contracts, set appVersion to v3.0.0 and prepare
  [release notes](../release-notes/v3.0.0.md). The image workflow derives
  application tags and the digest overlay at publication time.
- [ ] Record functional acceptance and the disposition of each environment
  check below. Document any limits on production claims.
- [ ] Review the complete [gateway diff](https://github.com/bishoku/vmcp/pull/184).
  Run required checks without unexpected skips on the final head, including
  Linux integration, browser, real SDK, SQL budgets and security scans.
  Repeat packaging, installation and recovery checks against that revision.
- [ ] Obtain merge approval, verify main and its checks, then obtain separate
  approval to publish v3.0.0. Record immutable commit and artifact identities.

## R6 local verification

The contract validator checked 126 operations, six captured examples and the
invocation contract. Helm lint, 17 chart tests and 52 installer tests passed.
The packaged chart rendered with production values. Upgrade, bundled and
Kustomize rendering also passed. Local rendering used example digests.
Verify actual signed image identities and release assets at publication.

On macOS the public CLI package passed upload and embedded execution tests.
PostgreSQL 17 and Redis backed the race run. Control-plane and tool SQL
budgets passed, including target quotas on and off. Go vet passed. The
opt-in background plan test also passed separately with required integration
enabled on stock PostgreSQL. Linux trust roots, Kafka, RabbitMQ, WireMock
and the pinned interoperability matrix still require the full CI services.

## Earlier evidence

The following rehearsals span multiple revisions. Repeat release checks on
the exact candidate.


At gateway `1a77637` the last four runtime fixes followed the tested PR
revision `09b3b55`. They cover retention progress, WASI services, catalog
pagination and notifications, and background database work. Local checks
included Go race tests, vet, PostgreSQL 17, Redis, both quota settings and
two gateway pods exercising revocation, recovery, SSE, pod loss and shared
quota. The SDK comparison at that point used `e28c2c0`.

## R1 and R2 — reproducible inputs and deployment

- Original gateway baseline `5512dfb`, public [SDK candidate](https://github.com/bishoku/vmcp-tools/commit/b948825bd1ce62751c986dc9c45b5a3e57483daf),
  ABI c1, TinyGo 0.45.0. A clean Go module cache resolved the public commit.
  The scaffold, tests, mocks and validation ran without a sibling checkout.
  The published module includes Apache 2.0 and NOTICE.
- Helm lint and 17 chart tests passed. The packaged Kustomize app rendered
  disabled by default and with the documented 512 MiB patch. Compose started
  with a positive budget. The Helm smoke exercised install, MCP, Omni upgrade
  and rolling restart. Web formatting, lint, 390 tests, build, API example
  validation and wiki generation passed locally.
- Follow [runtime sizing](../docs/composite-embedded.md), [TLS](../docs/Upstream-TLS.md)
  and [pool signals](../docs/OBSERVABILITY.md#embedded-wasm-pools). Check each
  replica's publication counts even when the gateway is ready. Local certificate
  tests use synthetic trust material. Verify the actual CA chain and alert
  routing in the destination cluster. Keep plugin packages outside GitOps.

## R3 — installation and reversal

PostgreSQL 17 accepted a fresh install and retry. Migration tests covered
rollback, tenant mismatch, partial and complete legacy schemas, objects outside
the search path, mixed history and obsolete development baselines. Role grants
applied. Rotation and recovery tests checked old and new keys and rejected
wrong row and tenant bindings. The extended
`TestLogicalRecoveryAcceptance` at `c06df1a` backed up two encrypted rows
and one unacknowledged export in 45 ms. Restore and decryption into a separate
database took 92 ms. After a synthetic HTTP 503 the restored exporter retried
with the same idempotency key. A further step did not resend the acknowledged
event. Consumers still need durable deduplication. This gives no production
RPO, PITR or archive recovery guarantee.

Two disposable Compose projects used separate databases, master keys and client
credentials. The v3 migrator refused a populated v2.4.9 database without changing
its audit count. Switching an authenticated echo client between endpoints gave
the following cumulative counts. The opposite credential was rejected at each
step. Both databases were dumped separately.

| Client destination | v2 events | v3 events |
|---|---:|---:|
| v2 | 18 | 15 |
| v3 | 18 | 18 |
| v2 again | 21 | 18 |

This rehearsal switched a client endpoint with synthetic data. Before a real
cutover, freeze writes, inventory pending approvals and exports, drain traffic
and audit queues, reconcile provider effects by operation ID, then preserve
both databases and matching key sets. Recreate grants and credentials on v3.
Check delivery receipts before routing traffic. On rollback stop new v3 calls,
reconcile ambiguous effects without automatic replay and restore the old
endpoint and credential together. Keep both histories through retention.
Real ingress propagation, outstanding business actions and external archive
restoration remain environment checks.

## R4 — two gateway pods

[Reproduction and predeclared thresholds](../benchmark/composite/README.md)
at `c06df1a`. Both runs used the same 100 distinct reactors built with SDK
`08ec39d`. The updated CLI validated all 100 and rebuilding the first with
`b948825` produced the same WASM digest. The gateway code did not change.
Both runs used one local arm64 kind node and PostgreSQL 17 in a separate pod.
The second adds 2 ms per outbound gateway database chunk via the test relay.
No real cross-host latency, TLS, authenticated session or production data
distribution is represented.

| Phase | Calls | Local p50 / p95 / p99 ms | Delayed p50 / p95 / p99 ms | SQL local / delayed |
|---|---:|---:|---:|---:|
| direct | 2,500 | 17.55 / 19.10 / 19.67 | 17.56 / 19.45 / 19.99 | 186 / 184 |
| echo | 2,500 | 49.87 / 52.35 / 53.40 | 49.56 / 52.32 / 53.42 | 185 / 187 |
| uniform | 15,000 | 17.61 / 19.98 / 21.06 | 18.07 / 19.85 / 20.88 | 1349 / 1349 |
| skew | 5,000 | 17.98 / 19.84 / 20.73 | 17.70 / 19.59 / 20.53 | 451 / 451 |
| burst | 5,000 | 17.55 / 19.17 / 20.33 | 17.49 / 19.16 / 20.44 | 305 / 306 |
| recovery | 2,500 | 17.62 / 19.80 / 20.64 | 17.79 / 19.90 / 21.03 | 227 / 241 |

Both runs met the local steady targets and completed the 500/s burst.
Each verified 32,500 root calls, 55,000 composite steps and 175,000 admission
and outcome records with capture off. No pod restarted, no pool rejected work
and no metadata drop was observed. SQL deltas are cluster statement counts
between phase samples, including background work and asynchronous batches
that can cross phase boundaries. They do not measure per-call round trips.

| Run | Both ready by (s) | Peak RSS per pod (MiB) | Uniform mean checkout (ms) | WAL (MiB) |
|---|---:|---:|---:|---:|
| Local | 33.1 | 1669 / 1676 | 0.079 | 297.2 |
| Delayed | 34.3 | 1683 / 1684 | 0.089 | 297.3 |

At the end of uniform traffic the local pods each held 256 idle instances,
224 MiB of linear memory and the full 2 GiB reservation. Checkout includes
creation and eviction. A full reservation with reusable idle instances alone
is a poor scaling trigger. Watch rejection, checkout latency, CPU throttling
and RSS together. The 8 MiB fixture ceiling is much smaller than the default.
Repeat with real plugin limits and longer traffic before choosing replica
counts. Leave headroom for overlapping versions during a rollout.

### Audit comparison

On disposable PostgreSQL 17.11 with two CPUs and 2 GiB, run
`scripts/benchmark-audit.sh '^(fixed|delayed)$'` for 20 seconds per profile
with `VMCP_AUDIT_BENCH_SECONDS=20` and `VMCP_AUDIT_BENCH_MODE` set separately
to relax and strict. Also include large-random-fixed for relax. All profiles
passed evidence checks with zero failed or unsent calls, metadata drops and
marked omissions. The large profile allowed marked omissions. It captured
8,032 payloads including warmup.

| Mode and profile | Calls | p95 / p99 ms | pgx callbacks | WAL MiB |
|---|---:|---:|---:|---:|
| relax fixed | 24,000 | 1.31 / 2.04 | 24,487 | 186.6 |
| strict fixed | 24,000 | 10.99 / 24.46 | 52,306 | 190.6 |
| relax delayed | 6,390 | 3.50 / 4.22 | 6,471 | 18.2 |
| strict delayed | 2,014 | 11.04 / 13.56 | 6,042 | 6.0 |
| relax large random | 2,000 | 11.91 / 16.22 | 2,276 | 552.7 |

Fixed schedules 1,200/s with capture. Delayed is a single closed-loop client
without capture and adds 2 ms per database write. Large random schedules
100/s with 128 KiB response fields. Strict mean queue wait was 0.625 ms
fixed and 0.004 ms delayed. Relax drain checks took about one second.
These request-pool callback counts include individual batch entries and drain.
They cannot be equated with network round trips or the cluster-wide statement
counts above. WAL includes background writes. Large captured bodies dominate
storage even at modest throughput. See the [audit workload](../benchmark/audit/README.md)
for overload tests and separate evidence checks.

## R5 — isolation and failure evidence

- The Linux race suite covers tenant and team grants, evidence visibility,
  masking and encrypted payloads, private CA trust, TLS verification and mTLS.
  It exercises rotation, draining and bad reset retirement without replay.
  The SQL budget gates cover ordinary calls with and without a target quota.
  For warmed default relax REST and MCP calls the request budget is zero
  SQL when stateless and one with persisted sessions, plus applicable session
  refreshes. This holds with capture on or off in the fixture. The public
  embedded test also asserts zero foreground SQL with in-memory sessions.
  Background journal writes and snapshot refreshes still use PostgreSQL.
  The added measurement SQL runs only inside disposable tests.
- `scripts/test-composite-pods.sh` at `c06df1a` passed locally with the
  public `08ec39d` SDK artifact. Two real gateways exercise lag, revocation, recovery
  and shared quota. The test now removes a pod while its provider is handling
  a request. The caller observed failure, the other pod served a fresh request
  before replacement and the replacement served a new call. Provider counts
  excluded automatic replay in this scenario. A lost response can still
  conceal a completed external action.
- Strict admission failure prevents dispatch. A failed outcome after dispatch
  cannot undo the provider action. Crash, pressure and blocked admission tests
  cover these boundaries. Default relax can lose queued evidence on process
  death or sustained database failure. Pressure tests check explicit payload
  omission and recovery accounting. Choose strict when a durable admission
  is mandatory. Monitor missing outcomes and drops in either deployment.
- Restricted exporter, retry after HTTP failure, late commit, legal hold,
  Redis shared quota and denial during strict quota outage are covered by
  integration tests. These do not establish cross-region failover guarantees.
- On the first gateway CI run the private CA test timed out waiting for
  publication readiness before exercising TLS. CI now gives the control-plane
  package a separate race run to reduce CPU contention. Both runs feed the
  same mandatory no-skip gate. Preparation deadlines and assertions remain
  unchanged. Failure output includes the pending publication reasons.
- The tools scan initially found four advisories in required modules with no
  affected call path. The candidate now uses Go 1.27.4 and x/text 0.43.0.
  Its module scan passed and is part of CI. The clean public installation
  requires the documented Go version even in the temporary installer.
- Local gateway govulncheck and web npm audit reported no findings. The native image
  security job passed on the gateway baseline. Recheck the current PR head
  and repeat scans on the final release inputs.

## WASI contract and default memory rehearsal

The [vmcp-tools candidate](https://github.com/bishoku/vmcp-tools/commit/e28c2c0c4e3a41e84fd496ebe9458dd08c578dfb)
superseded the original R1 pin. Its tree matches the published merge commit. The package ABI stays c1.
The [runtime guide](../docs/composite-embedded.md#wasi-services-and-deadlines)
describes changes visible even to packages built before this fix.

- A direct WASI probe checked distinct random bytes in fresh instances and
  after reuse, current wall time, monotonic elapsed time and cancellation of
  a three-second wait by a 30 ms reset deadline.
- SDK and gateway race tests passed in the selected packages. With Go 1.27.4,
  a fresh module cache resolved the public candidate. A temporary plugin read
  secure bytes and checked time across a short sleep during reset. Both its
  TinyGo and standard Go builds passed mock and gateway reuse tests. The
  isolated v1.0.0 install rehearsal passed without creating a release tag.
- PostgreSQL integration exercised package upload, publication, version
  replacement and pool retirement. Ordinary tool SQL budgets passed with
  target quotas enabled and disabled. The control-plane SQL budget passed.
- A separate two-pod run with the new CLI fixture passed delayed snapshot,
  revocation, shared Redis quota and pod replacement checks without replay.

### Two pods with the default 64 MiB ceiling

Run `CAPACITY_DEFAULT_MEMORY=1 benchmark/composite/run.sh /path/to/packages`
with the same 100 previously built TinyGo packages as the 8 MiB rehearsal.
The new gateway ran all 500 tools without rebuilding those packages.
Both pods were ready within 36.2 seconds of the harness timer. Each had
a 2 GiB linear reservation budget and minIdle zero. The same local kind
topology, 15 ms synthetic providers, public stateless access and metadata-only
relax audit limitations apply.

| Phase | Calls | p50 ms | p95 ms | p99 ms |
|---|---:|---:|---:|---:|
| Direct REST | 2,500 | 17.28 | 19.02 | 19.92 |
| MCP echo | 2,500 | 49.98 | 52.72 | 54.35 |
| Uniform composite, 250/s | 15,000 | 18.01 | 20.06 | 20.83 |
| Skewed composite, 250/s | 5,000 | 17.56 | 19.52 | 20.53 |
| Burst, 500/s for 10 seconds | 5,000 | 17.56 | 19.14 | 20.03 |
| Recovery, 250/s | 2,500 | 17.83 | 20.06 | 28.93 |

All 32,500 calls and 55,000 REST steps completed. The harness verified
175,000 audit records, zero invalid trees, no pool rejection and no pod
restart. Peak RSS was 1,189 and 1,195 MiB. At the end of uniform traffic
each pod held 32 idle instances and 28 MiB of guest linear memory while
reserving the full 2 GiB. Mean checkout rose from the earlier 0.079 ms to
0.240 ms. The two runs used different gateway revisions, so this comparison
cannot isolate the effect of the ceiling.

Keep the default for now. Measure the actual package mix before assigning
warm floors. With 100 independent pools, one warm instance each at 64 MiB
would require at least 6,400 MiB of reservation on **each** replica. Adding
replicas distributes active work but repeats each floor. Monitor checkout
latency, rejections, CPU and RSS together. This rehearsal did not measure
peak RSS during a simultaneous fleet-wide version change. Guest tables,
compiled code and host buffers remain outside the linear memory limit.

## Retention under concurrent writes

The pre-R6 review reproduced stalled cleanup in the earlier journal implementation on PostgreSQL 17.
With 500 expired admissions before their 500 outcomes, two consecutive
passes each deleted zero rows. The old schedule also capped one continuously
running cleaner at 100,000 metadata records per 15 minutes, about 111/s.

The new regression locks one outcome and checks that 998 other records
expire, then both remaining records expire after unlock. Other tests cover
a protected first page, equal payload timestamps, oversized groups, concurrent
hold creation and restricted cleanup credentials. A local PostgreSQL 17
plan over 100,000 interleaved events removed a 1,000-row page in about
15 ms including triggers, inside a rolled-back transaction. This single
plan excludes commit and scheduling overhead.

To measure the paced worker, point `VMCP_TEST_DATABASE_URL` at a disposable
PostgreSQL 17 server with create-database privileges and run from `core/`:

```sh
go test -count=3 -run '^$' -bench '^BenchmarkRetentionWithWrites$' -benchtime=1x ./internal/audit
```

Each run starts with 40,000 expired events and writes 100 fresh events every
50 ms. Three local arm64 runs removed all expired records at 14,264–14,527
rows/s while inserting 1,996–1,997 rows/s. These are synthetic metadata rows
inserted directly into PostgreSQL. The experiment measures cleanup progress
with concurrent writes. It excludes gateway traffic, payloads, access-domain
fan-out, multiple replicas, exporters, long-history vacuum and remote latency.
Repeat with representative evidence before sizing production storage.

No migration or request-path query was added. The background worker spends
a short transaction per page, including a legal-hold lock before the delete
snapshot. Review the [cleanup role and metrics](../docs/AUDIT_OPERATIONS.md#cleanup-and-backlog)
before deployment. A separate cleanup login needs the documented lock grant.

## Background SQL evidence

On local PostgreSQL 17 a single publisher took 63 statements and 67.08 ms
to publish one changed list to 1,000 stored GET streams. An unchanged list
needed zero publication statements. This excludes live HTTP and client
refreshes. From core with pg_stat_statements and a disposable test database,
run `VMCP_TEST_CATALOG_STATS=1 go test -count=1 -v -run TestCatalogPublicationBudget ./internal/delivery`.
See [maintenance tests](../benchmark/audit/README.md#read-and-maintenance-tests)
for the audit fixtures.

| Single local sample, 200,000 events | Before | After | Shared buffer hits |
|---|---:|---:|---:|
| Incomplete audit count, fresh | 19.99 ms | 20.48 ms | 10,418 to 10,366 |
| Same after vacuum | 14.97 ms | 16.90 ms | 5,904 to 1,411 |
| Export queue fill, already delivered | 45.99 ms | 5.70 ms | 7,198 to 13,184 |

Counting showed no latency gain. Each replica waits 30–120 seconds between
samples depending on cost. Queue fill touched more buffers. Frequent restarts
can delay repair of older missing receipts because progress is in memory.
Monitor oldest undelivered age. In a separate 600-event rehearsal with two
exporters, retention and in-memory acknowledgments, 604 claims went from
1,292,518 to 17,047 buffer hits and elapsed time fell from 1.99 to 0.30 s.
Retention respected receipts and the held event. Repeat with a real sink.

## Target environment decisions

Record results or explicit deferral with an owner before release review.

- Sustain mixed traffic against remote PostgreSQL, including strict mode and
  realistic payloads. Measure peak pod RSS during overlapping plugin upgrades.
- Measure long-history audit reads during writes, exporter catch-up after an
  outage, concurrent cleanup, WAL and vacuum. Decide how long to retain
  incomplete relax evidence before considering automatic removal.
- Time restoration from an independently operated immutable archive and
  verify receipts, holds and recovery objectives. Verify CA trust and alerts.

See the [production roadmap](Production-Roadmap.md) for deferred work.
