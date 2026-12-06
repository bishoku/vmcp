# Control-plane SQL budgets

These measurements cover management API operations. They cannot estimate the
request cost of an agent tool call. For the latter see the
[v3 gateway measurements](../maintainer/V3_PRE_RELEASE.md) and the
[tool SQL regression tests](../core/internal/e2e/tool_sql_test.go).

## PostgreSQL 17 comparison

The same tagged HTTP test ran against production code from f44dc12 and the revised code on one disposable PostgreSQL 17 server. Each run used its own migrated database, a bootstrap administrator and five requests per case. Counts show the lowest warm observations, including transaction commands. CI requires all three limits to pass in the same request at least once in five attempts.

| Request under /api/v1 | Completed commands | Frontend writes | pg_stat_statements calls |
| --- | ---: | ---: | ---: |
| GET virtual-servers/chat | 12 → 10 | 12 → 10 | 12 → 10 |
| GET upstreams/crm | 28 → 19 | 28 → 17 | 28 → 17 |
| GET me/permissions | 5 → 5 | 5 → 5 | 5 → 5 |
| POST me/permissions/resolve, one upstream and three actions | 5 → 5 | 5 → 5 | 5 → 5 |
| POST configuration-access, 64 reads of one upstream | 5 → 5 | 5 → 5 | 5 → 5 |
| PATCH virtual-servers/chat, 1, 10 or 100 tools | 60 → 33 | 60 → 30 | 62 → 32 |

The intermediate build reused locked rows, consolidated tenant and ownership checks and returned the final resource version. At that point PATCH used 46 tracked calls and 44 protocol cycles, upstream GET used 26 of each and virtual server GET used 10 of each. Audit and selection changes account for the remaining reduction.

### Reading the counters

- PostgreSQL CommandComplete counts successful client commands. Server statement logs independently confirmed these counts.
- The driver writer counts outgoing protocol writes. Several commands can share one write. Preparing a statement can add writes. TCP packets and end-to-end network latency are outside this measurement.
- ReadyForQuery counts completed protocol cycles. The test logs these separately and discards protocol contents.
- pg_stat_statements counts database activity. In this fixture the deferred virtual server trigger contributes two statements during PATCH. The batched SET LOCAL commands appear in the server log but do not contribute to this counter in the measured PostgreSQL 17 configuration. This explains the final PATCH count of 33 + 2 − 3 = 32.

### Server execution time

For each request we summed PostgreSQL statement and execute durations, then took the median of five sums. The same server logged both runs with log_min_duration_statement=0 and log_parameter_max_length=0. These small local samples exclude separate parse and bind records, pool waits, network and HTTP work. They are descriptive and have no CI timing threshold.

| Request | f44dc12, ms | Revised, ms |
| --- | ---: | ---: |
| Virtual server GET | 0.185 | 0.168 |
| Upstream GET | 0.958 | 0.648 |
| PATCH 1 tool | 1.588 | 1.306 |
| PATCH 10 tools | 1.856 | 1.348 |
| PATCH 100 tools | 3.324 | 2.459 |

## Consistency and scope

Configuration requests verify tenant and revision before reusing the store's last policy. User-specific mappings and platform grants are applied afterward. Ordinary routes retain the pre-audit decision and transaction recheck. Permission resolution batches upstream, virtual server, team and project targets. Distinct configuration-access resources can still require individual lookups.

PATCH reuses its locked row and reads the response once after project changes and grant revocations. The ETag comes from that response. Tool writes remove absent keys and update changed values, including position and description basis. Statement-level revision triggers can advance the global revision multiple times. The response still reads the observed configuration revision after commit.

Audit admission pins revision and resource identity in one statement. Control events with at most one domain insert dependent records through RETURNING, so a duplicate event cannot acquire new provenance. Request, mutation and outcome retain their existing durability boundaries. Upstream GET and PATCH each use three explicit transactions instead of four.

## Reproduction

Use a dedicated disposable PostgreSQL instance with pg_stat_statements preloaded. Concurrent suites can evict statistics even across databases. Set VMCP_TEST_DATABASE_URL to that instance and run from core.

    go test -tags sqlbudget -count=1 -run '^TestSQLBudget$' -v ./internal/controlplane

The test creates a temporary database and installs the extension there. CI uses a separate PostgreSQL 17 container. To reproduce the comparison, keep the current test files and overlay the changed production Go files from f44dc12 with go test -overlay. The older code exceeds the new budgets as expected.

## Earlier PostgreSQL 16 baseline

The first phase measured pg_stat_statements calls on PostgreSQL 16. Keep this comparison separate from the paired PostgreSQL 17 run above.

| Request | 0c34989 | f44dc12 |
| --- | ---: | ---: |
| Virtual server GET | 22 | 12 |
| Upstream GET | 37 | 29 |
| Permissions | 103 | 5 |
| Resolve three actions | 17 | 5 |
| 64 checks on one upstream | 139 | 5 |
| PATCH 1 / 10 / 100 tools | 70 / 78 / 168 | 63 / 62 / 62 |
