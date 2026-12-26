# Unreleased

## Upgrade requires a maintenance window

The v3 revision 12 migration adds event counts and encrypted byte totals to
MCP operations and backfills them from retained replay events. Older writers
do not maintain these counters. Do not run a mixed-version rolling upgrade.

1. Back up PostgreSQL and retain the existing master keys and tenant settings.
2. Stop new traffic, drain active tools and streams, then stop old data-plane
   and control-plane replicas. Keep them stopped throughout migration.
3. Run the new migration once. With Helm, drain before the pre-upgrade hook.
   Allow time for the replay backfill and check the migration result.
4. Start the matching new versions, check readiness and test a tool call and
   replay before restoring traffic. Older binaries reject the newer schema.
   Helm rollback does not undo the migration. To revert, restore the matching
   pre-upgrade database and binaries together.

## Data plane

- A new session-based MCP call creates its operation and owned stream in one
  statement. A single atomic statement records each encrypted event, enforces
  the event and byte budgets, and marks terminal completion.
- Agent JWT revocations refresh in memory every minute by default. Configure
  `VMCP_JWT_REVOCATION_REFRESH_INTERVAL` on each data plane. Pods start with
  an empty list and retain their last successful list on read failure. A
  revoked token may be accepted until a successful refresh. Monitor the
  [denylist metrics](../docs/OBSERVABILITY.md#agent-jwt-denylist) on every pod.
