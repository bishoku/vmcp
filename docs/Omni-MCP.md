# Omni MCP

[Publication](#publication-and-access) · [Agent workflow](#agent-workflow-guidance-updated-in-v220) · [Deployment](#deployment) · [Search](#index-and-search) · [Audit](#omni-call-audit-and-discovery-diagnostics-v125) · [Verification](#local-verification-2026-10-27)

Omni is an optional, separately deployed entry point at `/mcp/v1/omni`. Existing
`/mcp/v1/virtual/{slug}` endpoints keep their current behavior. Omni exposes three
tools: `discover_tools`, `get_tool_schema`, and `invoke_tool`.

## Publication and access

Publication is opt-in (`omniEnabled` defaults to false). Enable
**Publish through Omni MCP** in a virtual server's editor. The server description
and its published tool descriptions are search inputs. Existing description
overrides can improve search without maintaining another catalog.

Publication does not grant access. Agent keys and OAuth identity bindings retain
their virtual-server assignments, IP restrictions and expiration/revocation rules.
Omni requires a runtime credential by default. With `VMCP_OMNI_ALLOW_ANONYMOUS=true`
on both DP and Omni, published vMCPs allowing anonymous direct access also permit
anonymous discovery, schema retrieval and invocation. Valid credentials see public
tools plus their assigned protected tools; supplied invalid credentials are rejected.
Anonymous search quotas use the verified client IP. Projects remain organizational boundaries, not an additional set
of runtime grants. Upstream ownership approvals, policy filtering and PII-safe
published tool schemas remain authoritative.

References identify `(virtual server, exposed tool name)` within the configured
data-plane's tenant. They are not capabilities or secrets. Omni cannot select an
arbitrary data-plane or upstream URL. Deploy one Omni instance/group per tenant's
gateway boundary; cross-tenant federation is outside this version.

## Agent workflow guidance (updated in v2.2.0)

Omni supplies English `initialize.instructions` and tool descriptions recommending
this workflow: `discover_tools` → `get_tool_schema` → `invoke_tool` with the current
`schema_version`. Describe the needed capability in the context of the user's goal
and preserve explicit `project` scope. Discovery searches the authorized catalog
directly; agents do not need to discover or select a server first.

Treat the returned `tool_ref` as opaque and use it unchanged. It preserves the
virtual-server/exposed-tool route and its execution, policy, quota, and audit
context. Similar tool names do not make different references interchangeable.

The full English guide is a static Markdown resource at
`omni://guides/discovery-workflow/v1`, advertised by `resources/list`. Read it with:

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "method": "resources/read",
  "params": {"uri": "omni://guides/discovery-workflow/v1"}
}
```

See the [embedded guide source](../core/internal/omni/discovery-workflow-v1.md)
for examples, project scope, opaque references, schema refresh and uncertain
invocation handling. Resource requests use the existing runtime authorization
checks, including anonymous access only when configured. The resource contains no
caller inventory or credentials, and reading an unknown URI never fetches it.
There are no resource templates or subscriptions.

Clients decide whether to include server instructions and resources in their
model context. This guidance does not enforce a call sequence or deduplicate
search results. Omni exposes exactly three tools and does not advertise prompts.

### Migrating from the four-tool API

v2.2.0 removes `discover_server` and the `server_id` input filter. Existing clients
must start with `discover_tools` using `query`, optional `project`, and optional
`limit`. Refresh cached tool definitions and instructions after upgrading. Removed
tool calls and removed input fields return an invalid-parameters error.
Server metadata in results and internal routing remain available; schema retrieval
and invocation continue to use `tool_ref`, without a separate server input.

## Deployment

For Docker, Compose, native binaries, environment variables, reverse proxy and
upgrade steps, see [Install without Helm](Omni-MCP-Installation.md).

Build `core/cmd/omni-mcp`, or build `core/Dockerfile` with `SERVICE=omni-mcp`.
Helm supports an optional `omni` workload (disabled by default). It receives no
database credentials or master encryption key. The chart routes only the MCP
endpoint and OAuth resource metadata through public ingress, never `/internal/*`.

Minimum settings:

| Process | Setting | Purpose |
|---|---|---|
| DP, Omni | `VMCP_OMNI_ALLOW_ANONYMOUS` | `false`; explicit opt-in for published anonymous vMCPs (since v1.2.2) |
| All three | `VMCP_OMNI_SECRET` | Random shared internal credential, at least 32 characters |
| Omni | `VMCP_OMNI_DATA_PLANE_URL` | Fixed internal data-plane URL |
| Control-plane | `VMCP_OMNI_URL` | Fixed internal Omni URL |
| Omni / control-plane | `VMCP_OMNI_PUBLIC_URL` | Public base URL, without `/mcp/v1/omni` |
| Omni | `VMCP_AGENT_OIDC_ISSUER` | Same issuer as the gateway when OAuth is enabled |
| Omni | `VMCP_OMNI_EMBEDDING_URL` | Explicit embeddings HTTP endpoint, including its path |
| Omni | `VMCP_OMNI_EMBEDDING_MODEL` | Explicit model name |
| Omni | `VMCP_OMNI_EMBEDDING_INSECURE_SKIP_VERIFY` | `false`; explicit opt-in to skip embedding TLS certificate and hostname verification (since v1.2.1) |
| Omni | `VMCP_OMNI_EMBEDDING_KEY` | Optional provider credential |
| Omni | `VMCP_OMNI_REFRESH_INTERVAL` | Catalog refresh interval, default `30s` |
| Omni | `VMCP_OMNI_SEARCH_LIMIT` | Searches per credential per minute per replica, default `120` |
| Omni | `VMCP_LISTEN` | Listen address, default `:8090` (Helm uses `:8080`) |

Use TLS or a trusted, isolated cluster network for the internal links. Both the
component secret and the original runtime identity are required for caller
operations. The component secret alone can read the published indexing catalog
but cannot invoke tools. It must never be distributed to clients. Internal routes
must not be exposed by an external reverse proxy. Public ingress must strip or
ignore caller-supplied forwarding headers; configure `VMCP_TRUSTED_PROXIES` only
for actual trusted proxy peers.

Omni and data-plane are parts of **one logical OAuth protected gateway resource**.
The data-plane validates the original access token with its configured issuer and
audience on every operation. Configure the IdP and public resource URLs accordingly;
this implementation is not delegation between independent OAuth resources and
does not forward client tokens to an upstream service. Separate-resource token
exchange is not implemented. Upstream credentials continue to be supplied by the
data-plane's existing configuration.

For local Compose, layer `deploy/docker-compose.omni.yml` over the base compose
file and provide a random `VMCP_OMNI_SECRET`. The optional overlay binds Omni to
localhost. Do not use localhost HTTP as a production credential transport.

## Index and search

The control-plane remains the source of configuration. Rather than introducing a
second ownership/policy compiler there, the Omni worker reads the data-plane's
already-published catalog through an authenticated private interface. This is a
deliberate implementation simplification: approval filtering and description/PII
handling have one source of truth.

The index lives in Omni memory, with bounded document count (100,000), provider
batch size (32) and dimensions (4,096). It contains metadata and optional vectors,
not full schemas or compiled upstream clients. The data-plane caches only its published
metadata and hashes by snapshot revision; it never caches caller authorization.
Changed documents are re-embedded;
unchanged vectors are reused only within the same embedding profile. The quality
update checks a consistent vector dimension across batches and queries and exposes
embedded-document coverage. Incomplete authorized coverage uses a uniform lexical
`hybrid-degraded` path instead of mixing incompatible scores. Restart rebuilds the index. Each replica builds its
own index; large replica counts may justify a persistent shared index later.

Configure an OpenAI-compatible embeddings API, including a self-hosted model, to
use hybrid keyword + cosine search. There is **no implicit external provider**.
See [embedding model requirements and configuration](Omni-MCP-Embedding.md) for
vector dimensions, API-key-free on-prem setup, API compatibility, fixed limits
and model changes.
Without configuration the service explicitly reports `keyword`; provider failures
report degraded/fallback mode. Metadata and search queries are sent to the selected
embedding provider, never tool results or gateway credentials. Choose a provider
approved for that metadata. Search relevance requires evaluation on institution-
specific intent examples; no universal similarity threshold is assumed.

The index does not change runtime `config_revision`. Authorization is obtained
from a freshness-checked snapshot before scoring and checked again before returning
search results. Only matching current metadata hashes can be returned. Revoked,
unpublished or changed entries are hidden even when the index is old. Newly
published/changed entries may not appear until refresh. Schema and invocation
perform fresh target authorization independently. Authorization outages fail closed.

## Protocol and invocation

Example tool arguments:

```json
{"name":"discover_tools","arguments":{"query":"find a customer's open orders","limit":5}}
```

Tool references use `server_slug/tool_name`, for example
`support/github__create_issue`. The first slash separates the server slug from
the complete exposed tool name; slashes within tool names are preserved.
References are deterministic for that pair and change when either name changes.
Legacy Base64 references are not accepted. Copy the returned reference exactly;
do not construct it or normalize its case or characters.

Use a returned `tool_ref` with `get_tool_schema`. Pass its `schema_version` with
`invoke_tool` to reject an outdated schema before execution. Successful invocation
returns the original MCP tool result, including `isError` and structured content;
it is not nested inside another tool result. The reference alone grants no access.
`schema_version` is the full SHA-256 digest encoded as unpadded Base64URL
(43 characters). It remains optional on invocation; omitting it skips the
schema-version check.

This first version implements stateless Streamable HTTP JSON request/response and
synchronous tools. It does not advertise sampling, elicitation, resources, prompts,
server-initiated streams, resumable delivery or async task capabilities. Each
invocation gets an isolated transient upstream session and uses the existing
call/policy/audit/limit path. This avoids sharing client capabilities or credentials
between agents but adds session setup cost for native MCP upstreams. REST upstreams
use the existing compiled REST path. Native MCP throughput must be measured before
assuming parity with long-lived direct MCP sessions. Writes are never automatically
retried by Omni.

The generic `invoke_tool` is conservatively marked potentially destructive and
non-idempotent. Agents must inspect the discovered schema/annotations and obtain
any necessary user approval. Search descriptions are untrusted metadata, not
instructions. Upstream/tool invocation security policies, including the selected user identity source, continue to apply. See [Invocation security](Invocation-Security.md).

## Optional reranking

After bounded authorized retrieval, the optional rerank stage can reorder a small
candidate pool and omit scores below a model-calibrated floor. It refreshes access
before external model dispatch and retains the final access check. Rerank is off
by default; see the [rerank API/configuration and calibration guide](Omni-MCP-Reranking.md).

## UI and operations

The **Omni MCP** screen shows endpoint and connection configuration. Platform
admins additionally see global index status and can request a refresh. Index refresh
is asynchronous and incremental; it does not mutate runtime configuration.

**Try discovery** requires an explicitly entered runtime credential. The browser
keeps it only in component memory and sends it in a dedicated request header, not
in the management audit payload or browser storage. Management session permissions
are never reused as runtime access. Preview can search and read schemas, not invoke.
Changing/clearing the credential clears results. Audit events for invocation use
`action=omni/tools/call` and retain the original runtime actor, target and trace ID.

Omni exposes `/healthz`, `/readyz`, and `/metrics`. HTTP counters/latency and index
readiness/document/revision gauges can be scraped on the private network. Discovery
has a separate per-replica credential rate limit and a 64-request concurrency bound;
existing invocation limits remain in the data-plane. It is not a distributed search
quota. Full authorized manifests are currently fetched for search, so discovery
load is additional data-plane work and is covered by the 1,000-tool acceptance profile.

## Omni call audit and discovery diagnostics (v1.2.5+)

Agent calls to `discover_tools`, `get_tool_schema` and
`invoke_tool` are recorded under **Activity → Omni MCP**. Each call has an
admission/outcome lifecycle, verified runtime identity/IP, an operation ID,
configuration and audit policy revision, duration and outcome. Search no-match is
recorded separately from an RPC/provider error. Routine HTTP health checks,
index refresh and protocol notifications are not Omni tool-call operations.
Invalid origin/protocol/body requests rejected before a tool call can be decoded
remain HTTP guard failures rather than discovery operations.

In **Settings → Audit capture & masking**, configure independently:

| Capture scope | Stored payload |
|---|---|
| Omni MCP calls | Actual client JSON-RPC request and response |
| Omni discovery pipeline | Counts, bounded candidate samples, scores and stage decisions |
| Omni embedding provider | Query embedding model request/response, including vectors when small enough |
| Omni reranker provider | Model request/response for freshly authorized candidates |

All payload capture defaults off. Summary metadata remains recorded. Enable
**Include candidate identities, rankings and scores** for pipeline candidate
samples; **Include unauthorized candidate samples** is a separate opt-in.
Samples default to 100 per stage, with an enforced maximum of 200. This setting
only changes stored diagnostics; it never broadens discovery or sends unauthorized
metadata to an embedding/reranking model.

The pipeline reports authorization/scope counts, query embedding state/timing,
retrieval candidates, RRF lexical/vector candidate windows when applicable,
pre-rerank access changes, reranker scores and score/no-match/confidence decisions,
and the final access-filtered results. An embedding provider returns vectors,
not tool identities; Omni computes retrieval candidates locally. Unauthorized
entries are excluded before scoring and appear as an authorization count (or an
explicitly enabled bounded identity sample), never a fabricated relevance score.
Server/project exclusions are counted independently. Diagnostics describe stages
that actually ran; they do not score the complete catalog merely for audit.

Each operation retains its initial policy even if Settings change mid-call.
Payloads use existing encryption, mandatory secret filters, global/local masking,
retention, byte limits, administrator-only payload access and exporter opt-in.
Because Omni crosses resource contexts, its payloads conservatively apply the
union of pinned local masking rules in addition to global rules. Previewing an
Omni capture scope uses the same conservative policy. This can mask more text
than a single virtual-server call. Provider endpoints and authorization headers
are never captured; a known model API key is removed if a provider echoes it.

Trace limits are explicit: up to 32 stages, 64 KiB of detail per stage/provider
body and a 512 KiB detail budget per call, further subject to the normal audit
payload limit. Oversized or unparsed provider bodies may be omitted. Counts and
omission indicators remain visible; enabling capture later cannot recover old
payloads. Full 60,000-tool exclusion lists are deliberately not retained.
Model payload bodies are stored as separate child events and never piggyback on
the pipeline payload switch. Background document-indexing model calls remain
operational logs/metrics, not agent discovery audit payloads.

In an audit operation, inspect **Discovery pipeline** to see its summary, then
explicitly load the administrator-protected payload for stages/candidates.
Model child operations have their own request/response payload views. Omni
`invoke_tool` is the explicit parent of the normal virtual-server operation and
its upstream attempts. The Omni activity filter and operation-ID query include
these descendants. Separate discovery and invocation calls are not implicitly
linked merely because they share an agent key, request ID or trace ID.

Omni still has no database credential or master key. The authenticated private
`/internal/omni/audit/begin` and `/internal/omni/audit/complete` bridge uses the
data plane's existing audit runtime. Operation tickets are encrypted, expire
after ten minutes, bind to the original credential/IP, and work across DP
replicas sharing the master key. Finalization can record a revoked caller's
already-admitted outcome but cannot authorize another invocation. Keep all
`/internal/*` routes private as before.

Strict mode requires durable admission before dispatch and acknowledged outcome
storage before returning success. If final audit persistence fails, the caller
gets 503 and the operation may already have executed: never automatically retry
an invocation. Missing outcomes remain incomplete. Relax mode uses the existing
bounded asynchronous audit queue and loss counters. Deploy matching Omni and
DP binaries/images together; the new Omni audit bridge requires the matching DP.
See [audit durability](AUDIT_DURABILITY.md) for the failure behavior of each mode.

## Local verification (2026-10-27)

- Migration/create/update/patch behavior verified against an isolated PostgreSQL 17.
- Native MCP search → schema → invocation verified with the pinned TypeScript SDK.
- OAuth audience, identity binding, client IP restrictions, revoked keys, removed
  tools, publication disablement and stale authorization snapshots covered by tests.
- A revocation between ranking and result delivery is tested explicitly.
- All Go packages passed `go test -race ./...` with PostgreSQL and WireMock available.
  Release CI additionally passed the Redis/Kafka/RabbitMQ integration suites.
- Web: 250 unit tests, 158 browser tests, build/lint and 73 OpenAPI operations passed.
- Helm rendering/regression and release artifact assembly tests passed.

An earlier development microbenchmark (before the final lexical-token correction;
Intel Xeon Silver 4216, amd64) measured the
ranking loop with an already-built index and authorization manifest, excluding
network, embedding, authorization fetch and tool execution:

| Documents | Initial implementation | Bounded top-K implementation | Allocated bytes/query after |
|---|---:|---:|---:|
| 6,000 | 6.19 ms/query | 0.48 ms/query | 2,816 |
| 60,000 | 81.72 ms/query | 6.97 ms/query | 2,816 |

These single local runs are diagnostic, not production latency/TPS acceptance.
Reproduce with `go test ./internal/omni -run '^$' -bench BenchmarkAuthorizedSearch -benchmem`
from `core/`.

The v1.2.0 end-to-end acceptance used 1,000 tools and 100 TPS in three ten-minute
phases, plus live bilingual relevance and loaded governance revocation checks.
See [results, provider fallback and resource costs — local evidence](../benchmark/results/README.md).
The synthetic development corpus passed with the tested multilingual MPNet model;
institution-specific held-out relevance still requires separate validation.

## Caller metadata and conversation correlation

`invoke_tool` preserves outer `params._meta` through the virtual call boundary.
Existing upstream Caller context selection still controls what is forwarded.
Optional agent key and identity binding metadata mappings correlate discovery and invocation audit
records across transient execution sessions. See [Conversation audit correlation](Audit-Conversation-Correlation.md)
for configuration, limits, permissions and migration requirements.
