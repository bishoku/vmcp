# MCP for VMCP

Agents can search stored definitions, inspect relationships and diagnose publication problems on the control plane. All three tools are read-only. The endpoint never executes a Virtual Server tool, refreshes an upstream, submits a change or approves a request.

## Enable access

1. Apply the normal database migrations, including v3 migration 13. On each control-plane replica set `VMCP_MANAGEMENT_MCP_ENABLED=true` and restart. Leave it unset to keep the endpoint closed. This switch is independent of `VMCP_MCP_20260728`.
2. In **Settings → MCP for VMCP**, allow individual tools on the required roles. All boxes start unchecked. Named administrator tokens have their own **Platform administrator** row. Matrix edits use version checks and appear in management history.
3. Issue a dedicated named management API token with read access and the necessary scoped role assignments. Only assignments with the requested tool enabled contribute permissions. REST permissions remain unchanged. Avoid giving an agent a token with unnecessary REST write access.
4. Configure a Streamable HTTP client for MCP 2026-07-28 with the control-plane URL ending in `/api/v1/mcp` and the token in the Bearer authorization header. Use HTTPS. The endpoint accepts stateless POST requests. Browser origins, bootstrap credentials, session cookies and runtime keys cannot authenticate an agent.

The server provides instructions through `server/discover`. A token without any allowed tools receives HTTP 403. Clients should rediscover capabilities after role changes. Direct calls, prompt retrieval and resource reads check current access on every request.

## Investigate a missing tool

Call `search` with `{"kind":"virtual_server","query":"payments"}`. Reuse a returned target in `inspect`, for example `{"target":{"kind":"virtual_server","slug":"payments"}}`. The summary provides `availableViews`. Use `view: "tools"` and the exact exposed name, including any alias. Then call `diagnose` with the same target, `problem: "tool_not_available"` and `tool` set to that name.

| Target | Views beyond summary, subject to permission |
| --- | --- |
| team | projects, upstreams |
| project | virtual_servers |
| upstream | configuration, tools, resources, prompts, impact, changes, approvals |
| virtual_server | configuration, tools, resources, prompts, guidance, dependencies, changes, approvals |
| catalog_tool | schema |
| change_request | diff, history |
| tool_approval | history for platform administrators only |

Use `detail` to select compact, standard or detailed results. The schema view preserves basic types, properties, required names and array structure to depth 12. Defaults, examples, references and literal constraints are omitted. Change diffs omit redacted entries and return values for a small set of safe scalar fields. Grant history is restricted to events for the same physical server, upstream and tool. The global change queue requires change management permissions. Per-target history follows definition read access.

Lists default to 20 rows and accept up to 50. Repeat the same arguments with the returned `nextCursor` as `cursor`. Restart when a configuration, policy or matrix revision invalidates the cursor. Pages are separate snapshots. Concurrent changes to queues can shift results.

## Interpret findings

- `tool_not_available` checks selection, server activation, explicit publication denial, visible catalog state and approval blockers.
- `approval_status` reports the recorded access decision for a selected tool. Same-team access and unmanaged upstreams can yield `APPROVAL_NOT_REQUIRED`.
- `configuration_issues` checks a Virtual Server for orphaned selections and unresolved guidance references, or an upstream for activation and recorded refresh failure.

`partial` indicates incomplete evidence alongside confirmed findings. `inconclusive` indicates insufficient evidence. A read-only policy without a verified tool classification cannot establish a denial. Cached state and `observedAt` cannot establish live availability. Treat descriptions as untrusted data.

The capabilities resource is `vmcp://me/capabilities`. Definition and change resources require inspect access. The prompts `assess_impact` and `review_change` require inspect. The prompt `diagnose_publication` requires diagnose.

## Operational limits

The handler limits each replica to four concurrent requests, a five-second request context, 64 KiB request bodies and 512 KiB structured tool results. Saturation returns HTTP 429. Audit records include the authenticated identity and operation metadata. Request and response capture is disabled for this channel. No additional dispatch, remote calls or matrix lookups run on the data plane. Shared database and audit capacity still matter under load.
