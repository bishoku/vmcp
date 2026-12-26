# Audit log

[Investigate](#investigate-one-call) · [Guarantees](#choose-the-guarantee) · [System events](#background-work-and-meaningful-system-changes) · [Capture and masking](#payload-capture-and-masking) · [Visibility](#audit-list-and-detail-visibility)

## Search stored activity

Open **Show filters** to edit the criteria, then select **Search**. Opening the
list or editing a filter leaves the journal untouched. The collapsed panel shows
the pending filters. Changing pages or views uses the last submitted criteria.
The browser remembers the last successful search separately for each signed-in
identity. Filter values can include identifiers. Clear the filters and submit
another search to replace them on a shared computer.

The default **Last 5 minutes** window advances on Search. Presets cover
5, 15, 30 or 60 minutes. The maximum explicit range is one hour. Editing either date
fixes the range in local time. The start is inclusive and the end is exclusive.
Filter links carry the selected timestamps. A detail link opens the dialog
directly after authorization. The recipient sees only records they can read.
**Copy JSON** copies visible metadata without separately fetched payload bodies.

Pages contain up to 50 rows. Previous and Next follow cursors without
counting all matches. Sorting applies within the page. Operation pages retain
the first page’s upper event ID and expand links among matching, authorized
events. Retention and permission changes can still affect later pages.
Search again to include new activity.

## Investigate one call

1. Find the request in **Operations** by time, virtual server and exposed name.
   Keep the operation ID when narrowing the investigation.
2. Open **Details → Operation timeline**. The root represents the client call.
   Child rows show linked work. Overlapping durations can represent parallel
   calls. Adding them can exceed the elapsed time seen by the agent.
3. Select a row to inspect **Span attributes** and the visible request and
   response. Switch to **Raw events** to distinguish admission from outcome.
   This view uses audit evidence and works without an external tracing backend.
4. If a body is missing, check scope, capture policy, payload visibility,
   retention and `payloadState`. In particular, `omitted_overload` means the
   writer kept metadata under pressure. A blank body alone cannot explain why.

For example, a successful [customer overview](Composite-REST.md) with three
instrumented steps normally produces four operations in relax mode. With an
admission and outcome for each, that is eight records. The conditional risk
lookup adds a pair when it runs. Strict can also record nested provider attempts.
Counts depend on policy, visibility and which operations actually ran.

### Place a legal hold

In **Audit Log**, select **Search**, open **Details**, and expand **Technical
context & raw events**. Under **Stored records**, choose **Place legal hold**
on the relevant event. Enter a reason (up to 1,000 characters) and confirm.
Use a case reference and avoid sensitive data. Administrators and users with
tenant permission `audit.legal_hold.manage` can place holds on records they
can read. Payload access is not required.

A hold protects the record and retained evidence sharing its operation or
request ID from automatic cleanup. It cannot restore deleted evidence.
Repeating the action keeps the first reason. Only a database administrator
can release a hold.

## Choose the guarantee

Both planes default to `VMCP_AUDIT_MODE=relax`. Operations can succeed before
audit persistence. A crash, a full queue or a failed write can leave missing
records, including administrative changes. Select `strict` explicitly where
complete admission evidence is required.

In strict mode, protected tool/resource/prompt calls receive a durable PostgreSQL admission before dispatch and a separate outcome. A failed admission prevents dispatch. A missing outcome identifies in-flight or incomplete work; an upstream action may have completed even when outcome persistence fails and the client receives 503.

In strict mode, administrative mutations and their identifier-only audit records commit in the same database transaction. Privileged export and upstream metadata reads are also admitted and audited. Payload capture is disabled by default; credentials remain excluded by mandatory filters. See the optional capture policy below.

| Field | Meaning |
|---|---|
| `eventId`, `operationId`, `requestId`, `traceId` | Stable event identity and correlation; responses carry `X-Request-Id` |
| `stage`, `schemaVersion` | `event`, `admission`, `mutation` or `outcome`, and metadata schema version |
| `actorType`, `actorId`, `subject`, `issuer` | Credential identity and verified OAuth/SSO identity where applicable |
| `action`, `target`, `configRevision` | Operation, identifier-only target and observed/transaction revision |
| `time`, `virtualServer`, `method` | When, where and which method |
| `agentKey`, `clientIp` | Principal label and caller address |
| `tool`, `upstream` | Validated tool and upstream identifiers |
| `status` | `started`, `ok`, `tool_error`, `error` or `denied` |
| `reason`, `durationMs`, `redactions` | Fixed/configured reason, duration and masking count |

The Audit page's **Activity** filter separates **Virtual MCP calls**, **Control
plane API**, **System activity**, and **Upstream calls only**. The default is
**All activity**. Virtual MCP includes tool/resource/prompt call events plus
upstream attempts explicitly linked to a stored virtual parent operation. Control
plane API includes reads, writes and their linked upstream attempts. System
activity contains meaningful automatic catalog changes and historical maintenance
records. New routine discovery and subscription maintenance are operational logs
and metrics, not audit events.
Upstream calls only selects events recorded with upstream scope; system-scoped
upstream traffic stays under System activity.

The API accepts `activity=virtual|control|system|upstream|omni`. Filtering happens in
PostgreSQL before pagination and applies equally to Operations and Raw
events. Other filters still intersect it. Filter links preserve the selection.
The call's `virtualServer`, shared trace/request IDs or method name alone do not
establish its origin. Legacy/unclassified records remain visible under All
activity; an upstream record whose parent has been removed cannot be attributed
to a virtual/control operation by this filter.

`GET /api/v1/audit-events` supports cursor pagination or one-based `page` with `limit` and an exact `total`. Both `groupBy=operation` and `groupBy=conversation` support either mode.
For cursor reads omit `page`, pass the returned `nextCursor` unchanged as
`cursor` with the same filters and stop when it is null. Operation cursors
are opaque strings. Supply fixed RFC 3339 timestamps for stable pagination.
Broad reads without dates default to the last five minutes. A single date
anchors a one-hour window. Direct `eventId`, `operationId`, `requestId` and
`traceId` searches allow omitted dates to find older activity. Explicit
intervals over one hour return HTTP 422. Exact filters include `upstream`, `method`, `eventId` and `traceId`. Use `incomplete=true` for admissions without outcomes; this includes currently running calls. The Audit UI exposes this filter. `GET /api/v1/audit-status` reports durability counters and the persisted incomplete backlog.

The **Operations** view groups a tool call and its explicitly linked upstream
operations using `parentOperationId`. The parent tool outcome supplies the row's
status and duration; upstream attempts keep their own operation IDs and remain
individually inspectable in Details and **Raw events**. Shared request/trace IDs
alone never merge operations. Matching events are grouped before pagination. Filters and permissions can still exclude the parent or outcome. Open the parent operation to investigate.

`VMCP_AUDIT_RETENTION_DAYS` defaults to 90; `0` keeps everything. Incomplete operations are preserved until reconciliation; completed operation pairs are retained through the outcome cutoff. Explicit `best_effort` data-plane mode can lose queued events on overflow, prolonged shutdown failure or crash and does not provide complete coverage.

See [Audit durability](AUDIT_DURABILITY.md) for exact acknowledgement guarantees, outage and shutdown behavior, reconciliation, migration/rollback requirements and SIEM limitations. See [audit operations](AUDIT_OPERATIONS.md) for the separate
independent HTTPS/Kafka/RabbitMQ exporters, stable event IDs, legal holds and consumer-aware retention. Some
early catalog validation/denial paths still lack equivalent decision records;
complete denial coverage is on the [production roadmap](../maintainer/Production-Roadmap.md).

Configure destinations with [independent audit exporters](AUDIT_EXPORTERS.md).

## Background work and meaningful system changes

Automatic discovery does not create audit admissions/outcomes for each poll,
retry, connection or list request. Unchanged results update refresh freshness
without adding audit events or changing the configuration revision. Routine
resource-subscription activation, reconnects, lease renewal and worker shutdown
also do not create system audit lifecycles. The client's original subscribe /
unsubscribe requests retain their normal virtual-call auditing. Administrative
configuration/permission changes retain their existing audit behavior.

A discovered tool/resource/template/prompt addition, modification or removal,
capability change, or instructions change creates one `upstream.catalog_changed`
mutation event. Its upstream, configuration revision and bounded change summary
identify what changed. The summary includes sorted object identifiers, not
schemas, descriptions or instruction content; changes exceeding 8 KiB are
summarized by exact counts. Payload capture is not used for this metadata event.
Strict mode commits the catalog change and audit fact atomically: an audit write
failure rolls back the change for retry. Relax mode queues the fact after commit
and retains its documented loss guarantees. Failed probes produce no catalog
mutation event and retain their normal retry behavior.

Operational failures use warning logs; routine completions and subscription
activation use debug logs. Logs carry configured server identifiers and fixed
outcome/reason categories, without session IDs, resource URIs, payloads or raw
upstream errors. Both planes expose `vmcp_background_operations_total` with fixed
`activity` (`discovery`, `subscription`) and `outcome` labels. Discovery reports
`changed`, `unchanged`, `error` or `cancelled`; subscription workers report their
final `ok`, `error` or `cancelled` outcome when they finish. This counter is local
to each process and resets on restart.

System payload-capture settings do not re-enable routine maintenance auditing.
Existing audit history is retained; no records are deleted by this change.

## Payload capture and masking

Start with capture off. In **Settings → Audit capture & masking**, decide
which question requires a body before expanding access.

| Investigation | Start with | Check before enabling more capture |
|---|---|---|
| Who called a tool and how long did it take? | Operation metadata and timeline | Identity and detail permissions |
| What did the agent send or receive? | Virtual request or response scope | Masking preview with synthetic inputs |
| What did a REST dependency see? | Upstream scope and the linked step | Provider secrets and resource-local rules |
| What changed through the management API? | Control-plane events | Whether read bodies are necessary |
| Can an external consumer receive bodies? | Export consumer permissions | Retention, destination access and independent payload grants |

Set a byte limit and retention period, preview the effective rules, save and
verify with a fresh test call. Earlier uncaptured bodies cannot be reconstructed.
For changing live arguments or results, use [virtual server masking](PII-Masking.md).

**Payload omitted under load.** In relax mode the writer can save the event
without its body to preserve metadata. The audit list flags affected groups.
Details identify the affected request or response. The operation status and
reason remain unchanged. The API reports `payloadState=omitted_overload`,
the original byte count, the masking count and zero stored bytes. An authorized
payload read returns that state with null content. No body was persisted and
it cannot be recovered. Disabled capture and expiry have separate states.
Strict mode never makes this substitution.

The database stores optional encrypted bodies in `audit_payloads`, separate
from immutable metadata. Capture defaults to off. In **Settings → Audit capture &
masking**, administrators select `strict` or `relax`, request/response capture for
virtual calls, upstream calls, management APIs, the system payload scope and API
reads, a payload size limit, payload retention, global RE2 rules and exporter
consumer permissions. An empty mode uses each plane's `VMCP_AUDIT_MODE`, which defaults
to relax. The best_effort alias remains supported. Historical rows are marked `legacy`, not retrospectively
claimed as strict.

Both modes write metadata and any retained payload in one PostgreSQL transaction.
Strict acknowledges that transaction before dispatch and before returning a
normal outcome. Relax prepares masked, encrypted content and offers the
event to a bounded background queue, without waiting for database storage. Its
queue is bounded by both count and 32 MiB of accounted memory; overflow, process
crash and failed shutdown can lose entire events. A request may have an admission
without an outcome, or an outcome without a persisted admission in relax mode.
Neither absence proves execution failure. Preparation still consumes CPU in
relax mode; it intentionally avoids queuing raw, unmasked payloads.

The operation retains its starting mode and policy revision. Saving settings
never changes an operation halfway through. Configuration revision notifications
propagate settings to data-plane snapshots; `/audit-status` reports the applied
policy revision and mode. Control-plane mutations remain transactionally audited
in strict mode. In relax mode their mutation events are queued only after commit,
so audit failure cannot roll back the configuration change. A crash between the
configuration commit and enqueue is an accepted loss window.

Payloads represent the selected boundary: virtual requests contain MCP params,
virtual responses contain results/errors, MCP upstream records contain actual
protocol params/results, and REST upstream records contain the constructed method,
path, query and body plus the bounded service response with its HTTP status. Enabling upstream capture
adds separate admission/outcome records for protocol calls, including initialization
and caller-level retries, linked through `parentOperationId` and `requestId`.
Credential acquisition traffic and authorization headers are excluded. Transport
internal OAuth refresh/replay remains inside its enclosing protocol exchange.
Progress/logging notifications keep metadata evidence without accumulating stream
payloads. Static OpenAPI downloads are excluded from payload capture.

Audit masking never changes the messages forwarded to agents/upstreams. Mandatory
secret-field filters are followed by global and applicable virtual-server/upstream
rules. Local rules add protection; they cannot disable inherited global rules.
JSON objects and arrays encoded inside strings (including MCP text results) also
receive secret-field filtering within the same traversal budgets. Their outer
string type is preserved. If a regex matches the original encoded JSON string,
the entire string is redacted so decoding cannot defeat matches across JSON syntax.
Regex matches on a value are merged before replacement. JSON structure is
preserved; sensitive numeric values become redaction strings. Binary content is
omitted or replaced with a marker. Invalid, oversized and policy-excluded documents
have explicit states rather than unmasked fallbacks. The default stored-content
budget is 64 KiB, configurable up to 1 MiB. Input traversal also has independent
size, depth, node and match-count bounds. Rules cannot guarantee detection of
arbitrary secrets or personal information.

Local rules are managed on the virtual server's Protection screen and on the
saved upstream screen. Global and local panels share a request/response preview
helper backed by the production masking engine. Samples stay in component memory
and are excluded from audit payload capture. Local previews merge the edited
local rules with the current saved global/context policies and reject stale
revisions. Samples are interpreted at the selected boundary; the helper does not
call an upstream or predict its response. Saving settings uses optimistic
concurrency and rejects stale writes with HTTP 409. `auditSettings` is included in
configuration export/apply; applying it requires administrator access.

Authorization is always enforced for audit metadata, identity/details and request/response payloads.
Named tokens and OIDC subjects need explicit assignments, including verified claim/scope mappings.
No mode switch disables these checks.
Role and assignment administration is available in Access Management.

Records without
verified event context remain legacy and require tenant-level legacy grants;
current ownership and matching slugs never supply historical payload access.
Unknown directions/capture scopes require the separate unclassified grant.
Platform administrators have explicit full access. Stored resource
contexts enforce historical epoch and consumer boundaries. Omni discovery
payloads conservatively require the additional denied-diagnostics permission.
Policy/context checks precede ciphertext reads. Denied and nonexistent events use
the same 404 response; query parameters cannot change an event's recorded direction.
Payload responses use `Cache-Control: no-store`. Database/policy failures deny
access. Payload access decisions record metadata, never a second copy of the
viewed message. Existing legal-hold and cleanup retention behavior is preserved.

Payload reads are themselves audited, without recursively capturing their returned
content. Metadata lists do not load/decrypt payloads. Audit details fetch content
on demand and show when content has expired. Local policies are keyed by slug;
configuration export/apply can also manage policies for objects not yet created.

Payload retention defaults to seven days, independently of the metadata retention
environment setting. Metadata is retained until its payload has been released by
payload cleanup, even when metadata retention is shorter. Cleanup runs even when metadata retention is disabled. Legal
holds protect related payloads across the correlated request. Active consumers
configured to receive payloads retain pending content until a delivery snapshot
exists. Snapshots containing payloads are encrypted, frozen before first send and
reused byte-for-byte on retry; snapshots are cleared after acknowledged delivery.
Revoking payload export blocks pending payload snapshots rather than sending their
contents or changing their body under the same event ID.
Pending/dead deliveries can therefore retain encrypted content beyond its normal
expiry. Retention and external destination lifetimes must be operated together.

Exporters emit one combined message per audit event, not separate payload messages
or one collapsed message for an entire operation. Payload export is opt-in by
consumer name in Settings. Such exporters need `VMCP_MASTER_KEY` and the applicable
keyring/tenant configuration; metadata-only exporters can continue without a key.
Run the updated `deploy/postgres/audit-roles.sql` grants for the additional tables.
The secret rotation command includes payloads and pending export snapshots.

Verify writer and exporter permissions before enabling capture. Preserve payloads, settings and frozen envelopes with the database and keys.

The audit detail view opens in a wide modal (full screen on mobile). Select a
logical operation step to inspect its request and response side by side. The
summary uses the root outcome and its duration, not the sum of child durations.
Explicit parent IDs identify child relationships; incomplete selections remain
marked as incomplete. Technical context and every raw record are available in
an expandable section. Payloads are loaded on demand by administrators, with
capture-disabled, redacted, expired, and retrieval-error states kept distinct.

### Snapshot ownership provenance

Database triggers rotate epochs when an upstream
changes owner, a virtual server moves project, or its project's owner changes.
Deleting and recreating a slug creates a distinct resource identity. Metadata-only
edits preserve the epoch. Live resource assignments are disabled on transfer;
epoch-pinned historical assignments remain separate.

An authorized snapshot includes the deployment tenant, resource UUIDs, project and
owner team UUIDs, and epoch UUIDs. Each operation copies that context at admission;
its outcome and upstream attempts retain the same consumer context even if an
ownership transfer commits before completion. Provider identity is additional
evidence and does not grant the upstream owner access to consumer messages. No
ownership database lookup is added to dispatch. Existing freshness and pre-dispatch
authorization checks continue to govern whether a call can execute.

Event metadata, provenance and encrypted payload commit atomically in strict and
relax persistence paths. Replay does not add context to an already-existing legacy
event. Queue accounting includes provenance. Omni admission/completion tickets and
model-provider records retain a tenant context; these mixed discovery records do
not become project-readable through a parent operation ID.

Control-plane request producers now record verified tenant or resource contexts
using the rules below. Context-free maintenance facts remain legacy. Existing
event visibility and payload permissions always apply. Provisioned database roles
must include the provenance INSERT/SELECT privileges described in
[the role script](../deploy/postgres/audit-roles.sql). A snapshot missing a live
resource epoch is rejected. Preserve the original database and keys for historical access.

### Control-plane request and response scope

The administrative request audit pipeline now pins a server-owned context before
admission. An explicit route allowlist covers existing upstream and virtual-server
detail reads and normal PUT/PATCH/DELETE operations. Resource UUID, owner team,
project and epoch are read with the configuration revision in one repeatable-read
transaction. Historical payload reads use that persisted context, not today's
resource ownership.

Create/upsert-without-existing-target, collection reads, credentials, identity
bindings, governance, GitOps, imports and network test/refresh operations are tenant
scoped. PUT/PATCH documents containing a top-level `ownerTeam` or `project` key
also remain tenant scoped, even if the value is unchanged. Case variants accepted
by the JSON decoder follow the same rule. This conservative first implementation
does not expose transfer documents to either individual team. Network attempts
inherit their administrative parent's tenant context.

For resource-scoped writes, the store rechecks the pinned epoch after acquiring the
configuration revision lock. A concurrent transfer before mutation causes HTTP
412 with no configuration change. Resource-scoped responses are checked again
before payload persistence. If the epoch changed during the handler (including
deletion), the response is conservatively tenant scoped; its request retains the
original attempt context. This avoids recording data read from a new owner under
an old owner's grant. Mutation facts have a cloned context with their post-write
revision; changing them does not relabel admission/outcome evidence.

For all payload requests, `audit.payloads.request.read` and
`audit.payloads.response.read` remain independent. Management writes use capture
scope `control`; GET/HEAD payloads use `reads`; observed network boundaries use
`upstream`. Each requires its own allowlist entry. A `virtual` capture grant does
not open control-plane messages. Metadata-only roles receive no message bodies.
Preview, audit settings and payload-read responses remain excluded from recursive
payload capture. Mandatory secret masking still removes issued key/token values;
public key prefixes remain metadata.

### Audit list and detail visibility

For all audit lists, `audit.events.read` is required to list events. Resource
contexts are matched against historical team/project/epoch domains before SQL
pagination and conversation aggregation. Multiple consumer/target domains require
access to all of them. Context-free legacy metadata requires tenant-level
`audit.events.read` and `audit.legacy.events.read`; an ordinary scoped grant does
not reconstruct ownership from today's resource tables. There is no coarse-role fallback.

`audit.identities.read` controls actor ID, issuer, subject, agent key and client IP.
These fields are omitted from event responses without that permission. Identity
filters are forbidden without a relevant grant; when granted only for some scopes,
filtering is limited to those authorized scopes. Conversation credentials are
omitted unless every counted row permits identity visibility. `audit.details.read`
controls free-form reason and target fields and does not grant message bodies.
Conversation counts and incomplete-operation filters never include hidden events.

Event responses include metadata/identity/details capabilities, separate request
and response capabilities, and an authorization revision. List queries never read
ciphertext or include inline payload content. Capability calculation uses one batch
of immutable context metadata, not one payload request per row. The payload endpoint
still reauthorizes every explicit request.

The Audit UI uses these capabilities instead of the global admin/token-management
flag. Opening details, raw metadata, or a linked step never prefetches a message.
Only an explicit click on an authorized direction can request its payload. Missing
payload capabilities fail closed, including for an admin-shaped UI session. Unknown legacy
directions use a separate event-payload view rather than guessing from lifecycle
stage. Raw/copy views are restricted to known permitted metadata fields.

Closing or switching a step, changing a capability/revision, session expiry and a
new list refresh discard loaded messages and abort pending downloads. Late results
cannot repopulate a revoked or closed panel. Forbidden refreshes clear old metadata;
transient network errors may retain previously authorized rows with a warning.
There is no live permission-push channel: changes become visible at the next read;
already-delivered data cannot be recalled. Audit fetches and responses use no-store.

### Resource-local capture and masking
After upgrading, existing and new virtual servers and upstream tools default
to metadata only. To resume body capture, allow the direction in Settings
and enable Request or Response under **Audit payload capture and masking**
on each virtual server or upstream tool that needs it. Users with local audit
update permission can manage these selections within the global limits.

Virtual server choices cover all its tools. Upstream choices follow the native
tool name across discovery refreshes and apply independently across callers.
The same content may appear on both sides. Disabling one side does not
suppress the other. Global switches suspend local choices without clearing
them. Existing records keep their original retention and access rules.

For composite calls configure the underlying REST operations. A temporarily missing tool keeps its preferences and resumes them if the same name returns.

Resource pages use GET/PUT /api/v1/upstreams/{slug}/audit-settings or
/api/v1/virtual-servers/{slug}/audit-settings. They return local preferences, masking rules, the relevant global direction limits, available tool names and the shared revision.
Read requires audit.settings.read; save requires audit.redaction.local.update on that live resource.
Other resources and global settings cannot be included in a local write. A stale revision returns 409.
Global and mandatory masking remain active even when local rules are cleared.

The corresponding POST /audit-settings/preview suffix requires audit.settings.read and
audit.redaction.preview. It accepts only revision, local rules, direction and synthetic payload;
the server fixes the source and combines current global protection. Samples and local settings
bodies are excluded from audit payload capture. No saved messages are read.
