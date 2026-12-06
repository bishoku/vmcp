# Audit journal layout

The [installation schema](../../core/migrations/v3/00001_v3.sql) defines the
physical layout. Queries and exporters name their columns explicitly. Review
the export allowlist before exposing a new field.

- UUIDs, counters and timestamps sit together to limit alignment padding.
  Nullable text fields let different event types share the journal. PostgreSQL
  stores variable-length values according to their contents. Measure actual
  rows and indexes before replacing labels with numeric codes.
- Operation and request IDs link evidence across boundaries. Sequence IDs
  break timestamp ties for paging. Neither establishes transaction commit order.
- Conversation and access fields support scoped reads and historical visibility.
  Removing a field can change which evidence a reader can see.
- Payload ciphertext has separate retention. Metadata records capture state
  even when pressure prevents storing a body.

## Measure a layout change

From `core/`, set `VMCP_TEST_DATABASE_URL` to a disposable PostgreSQL server
where the test login can create databases.

```sh
VMCP_AUDIT_LAYOUT=1 VMCP_AUDIT_BENCH_SECONDS=5 go test -tags auditbench -count=3 -v -run '^TestAuditBaseline$/^(concurrent|fixed|large)$' ./internal/e2e
```

The fixture copies the same events into alternative layouts in a transaction
that rolls back. Compare row size, heap, indexes and WAL separately. The copy
excludes application encryption, related tables and normal commit behavior.
Use the [end-to-end workload](README.md) to check actual request costs.
