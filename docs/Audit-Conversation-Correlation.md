# Conversation audit correlation

Conversation IDs associate calls with an application conversation, independently
of MCP transport sessions. Configure optional extraction rules in **Audit correlation** when creating or editing an agent key or identity binding. The Antigravity preset fills its conversation and root
conversation metadata keys. Turn ID is optional. No client change or fixed vMCP
metadata namespace is required.

Mappings are JSON Pointers relative to `tools/call.params._meta`. Escape `/` inside
a key as `~1`, and `~` as `~0`. Nested objects and array indices are supported.

```json
{
  "auditCorrelation": {
    "conversationId": "/antigravity.google~1conversation_id",
    "rootConversationId": "/antigravity.google~1root_conversation_id"
  }
}
```

Create or PATCH an agent key or identity binding with this block. Omission on PATCH preserves the
mapping; `{ "auditCorrelation": {} }` disables it. Rotation preserves the mapping
and credential identity. Deleting/recreating a key creates a different identity
and therefore a different conversation group. Anonymous requests have no mapping.

For identity bindings, PUT and declarative apply also preserve the current mapping
when the field is absent. Export includes the mapping, including an empty object
when disabled. Explicitly setting or clearing it requires
`identity_bindings.audit_correlation.update` in addition to the normal write
permissions. This also applies to reapplying an exported binding. Agent keys
are excluded from declarative export and apply.

A path is limited to 512 bytes and 16 segments. Extracted IDs must be nonempty
strings, at most 256 bytes, without control characters. Metadata extraction is
bounded to 32 KiB. Missing, malformed or oversized optional correlation data never
rejects a tool call; the audit correlation status is `missing` or `invalid`. This
is separate from upstream Caller context rules, which can still require fields.
No IDs are inferred from `progressToken`, JSON-RPC request IDs, or earlier calls.
A missing turn remains absent. A missing root falls back to conversation ID for
grouping only; the original root field is not fabricated.

## Direct virtual MCP and Omni

Direct virtual MCP calls use the verified agent key or the binding selected for
the target virtual server. All three Omni tools use the credential selected when
the Omni audit operation starts. If a JWT matches multiple bindings, this initial
check can select a different binding from the one authorizing the target server.
The parent mapping determines correlation for the entire operation. For Omni invocation, outer `params._meta` is forwarded to
the private invocation bridge, then to the virtual tool call. It is not merged
into business arguments. Existing upstream Caller context configuration determines
which namespaced fields reach MCP upstream metadata or REST headers. Arbitrary
metadata and the caller's progress token are not automatically forwarded upstream.
Metadata is request-scoped and is never cached on a shared session/client.

Omni retains stateless client transport handling and creates a transient execution
session per invocation. Conversation IDs survive this execution boundary and are
inherited by virtual/upstream and discovery/provider audit children. This feature
does not add persistent Omni transport sessions, upstream connection reuse, or
progress notification relay. Existing direct MCP sessions are unchanged.

## Reading audit records

Use **Audit Log → Conversations** for database-aggregated summaries, then **View
operations** to inspect the existing operation trees. Conversation ID, root
conversation ID, turn ID and conversation group ID can also be filtered under
**Correlation filters** and appear in audit details.

A conversation group is a SHA-256 digest of a versioned, unambiguous tuple of the
immutable agent key or binding UUID and root ID (or conversation ID when root
is absent). All JWT subjects sharing one binding and root ID share one conversation
group. Clients must choose distinct IDs for unrelated conversations, including across
users of the same binding. Queries retain tenant and management access restrictions. Different credentials never merge solely because they report the
same ID. Direct and Omni calls can join when the same credential and root are supplied.
Root and child conversation IDs remain separately searchable within that group.
These client-supplied labels are correlation hints, not verified identities,
authorization, ownership, replay protection or an audit integrity guarantee.

API: `GET /api/v1/audit-events?groupBy=conversation` returns summaries with counts
for authorized records matching the active filters. `operations` counts distinct
root operations, excluding explicitly linked children; `errors` counts failed or
denied root outcomes. Groups are paginated **after aggregation** by their latest
record ID. Concurrent writes can move active groups between pages; refresh for a
current view. Time/status/stage filters also narrow counts. Calls without IDs are
excluded from conversation summaries but remain in Operations/Raw events.

Exact filters: `conversationId`, `rootConversationId`, `turnId`,
`conversationGroupId`. Existing filters and permissions still apply. Audit exporters
include the new database metadata fields in their existing envelopes.

## Storage and privacy

Extraction defaults off for existing and new keys and bindings. Enabling it stores the selected IDs
as searchable **audit metadata even when payload capture is off**. Use non-sensitive
opaque identifiers. Payload masking is separate and does not mask these indexed
correlation columns. Unselected fields (such as artifact filesystem paths) are not
promoted to indexed metadata; existing payload capture/masking still governs the
original request. Ordinary audit retention also covers correlation metadata.

Enabling extraction affects new calls. Historical rows are not backfilled.
