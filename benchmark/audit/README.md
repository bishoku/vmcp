# Audit reference workload

The benchmark defaults to strict for historical comparisons. The product
defaults to relax. Record the mode, capture policy, revision and database
settings with each result. See [journal layout](COLUMNS.md) and
[release measurements](../../maintainer/V3_PRE_RELEASE.md).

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
  payload presence. The [audit guarantees](../../docs/AUDIT_DURABILITY.md)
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

## Read and maintenance tests

Run from `core/` with `VMCP_TEST_DATABASE_URL` pointing to a disposable
PostgreSQL 17 server. The test login needs permission to create databases.
For maintenance measurements preload `pg_stat_statements` and allow extension
creation in the temporary databases.

```sh
VMCP_AUDIT_READ_BENCH=1 go test -tags auditbench -count=1 -timeout 15m -v -run '^TestAuditRead(Load|Skew)$' ./internal/store
VMCP_TEST_BACKGROUND_PLANS=1 go test -count=1 -v -run 'TestBackgroundSQLPlans|TestExportersAndRetentionShareJournal' ./internal/audit
go test -count=1 -v -run '^TestToolCallSQLBudget' ./internal/e2e
```

Set `VMCP_AUDIT_READ_ROWS=1000000` for the larger read fixture. Compare
request SQL separately from maintenance statements, buffer accesses and WAL.
The [historical measurements](https://github.com/bishoku/vmcp/tree/09b3b5535ae0507022111be071e7e7d867a6a621/benchmark/audit)
use earlier schemas and workloads.
