# Control-plane SQL budgets

PostgreSQL 16, bootstrap administrator, identical HTTP fixture on 0c34989 and the optimized branch. Counts include transaction commands. Each cell shows the minimum across five requests to reduce interference from asynchronous audit work. These are warm-path statement counts, not latency or network round trips.

| Request under /api/v1 | Before | After |
| --- | ---: | ---: |
| GET virtual-servers/chat | 22 | 12 |
| GET upstreams/crm | 37 | 29 |
| GET me/permissions | 103 | 5 |
| POST me/permissions/resolve, one upstream and three actions | 17 | 5 |
| POST configuration-access, 64 reads of the same upstream | 139 | 5 |
| PATCH virtual-servers/chat, 1 tool | 70 | 63 |
| Same PATCH, 10 tools | 78 | 62 |
| Same PATCH, 100 tools | 168 | 62 |

Run against a dedicated disposable PostgreSQL instance with pg_stat_statements preloaded. Concurrent suites can evict statistics even across databases. Set VMCP_TEST_DATABASE_URL to that instance and run from core:

    go test -tags sqlbudget -count=1 -run '^TestSQLBudget$' -v ./internal/controlplane

The test creates a temporary database and installs the extension there. To compare an older revision, use the same test file there and inspect the logged counts. The old implementation is expected to exceed the new budgets.

Configuration requests verify tenant and revision before reusing the last policy for that store. A miss reloads the full policy. User-specific mappings and platform grants are applied afterward. Resource lookups are reused only inside a read snapshot. Permission resolution batches upstream, virtual server, team and project targets. Different resources in configuration-access can still require separate queries.

Ordinary routes retain the pre-audit decision and the transaction check. Permission inspection validates the self operation inside the read transaction. Writes retain revision and ownership checks. The PATCH measurements show the remaining fixed cost, including audit work. Catalog filtering reduces rows independently of the statement count.
