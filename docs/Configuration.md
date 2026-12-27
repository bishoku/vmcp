# Configuration reference

[Shared](#shared) · [Control plane](#control-plane) · [Data plane](#data-plane) · [Health](#health-endpoints) · [Pools and telemetry](#pool-telemetry-identity-and-operational-services) · [Exporters](#independent-audit-exporter-processes) · [Omni](#optional-omni-mcp-process)

Use environment variables for process settings. Use the console or management
API for saved providers, grants, runtime protection and audit policy. A saved
audit mode takes precedence over the environment. Durations use Go syntax
(`30s`, `5m`). Roll out process changes consistently across replicas.

For Omni-specific settings see [installation](Omni-MCP-Installation.md).
Remove the retired `VMCP_APPROVAL_URL` and `VMCP_COMPOSITE_WORKER_ADDR`
settings before startup. Use [invocation policies](Invocation-Security.md)
and the [embedded runtime](composite-embedded.md).

## Shared

| Variable | Default | Used by | Meaning |
|---|---|---|---|
| `VMCP_MCP_20260728` | unset | both and Omni | Set to `1` consistently for [modern tools and Virtual Server catalogs](MCP_PROTOCOL_CONTRACT.md). The default supports 2025-06-18. |
| `VMCP_MANAGEMENT_MCP_ENABLED` | false | control plane | Enable [MCP for VMCP](Management-MCP.md) with `true`. Role access starts closed. |
| `VMCP_OMNI_SECRET` | unset | both and Omni | Shared private bridge credential when using Omni. See [Omni deployment](Omni-MCP.md#deployment). |
| `VMCP_OMNI_ALLOW_ANONYMOUS` | `false` | data plane and Omni | Explicit opt-in for anonymous access to published anonymous servers. |
| `VMCP_AUDIT_MODE` | `relax` | both | Both planes use best-effort asynchronous recording by default. Records can be lost. Use `strict` for durable admission and atomic configuration audit. Explicit stored policy overrides the environment. `best_effort` aliases `relax`. |
| `VMCP_DATABASE_URL` | required | both | PostgreSQL connection string |
| `VMCP_EGRESS_ALLOW_CIDRS` | empty | both | Comma-separated private/loopback CIDRs allowed for MCP and REST upstreams and upstream OAuth token endpoints; metadata and prohibited destinations remain denied |
| `VMCP_EGRESS_ALLOW_HOSTS` | empty | both | Optional exact DNS names/IP literals allowed for outbound provider and token HTTP traffic; when empty, public unicast destinations are allowed. Host grants do not override private CIDR checks |
| `VMCP_MASTER_KEY` | required | both | Base64 32-byte key (`openssl rand -base64 32`) protecting credentials and other encrypted records. Retain recovery keys; use the reader-first keyring/rotation procedure rather than replacing it blindly. Both planes in one tenant share the keyring |

## Control plane

| Variable | Default | Meaning |
|---|---|---|
| `VMCP_WIREMOCK_URL` | unset | Internal WireMock origin. Enables [mock upstream management](Mock-Upstreams.md). |
| `VMCP_ADMIN_TOKEN` | required | Bootstrap admin token (admin role) |
| `VMCP_CP_ADDR` | `:8081` | Listen address |
| `VMCP_MCP_DISCOVERY_INTERVAL` | `10m` | Minimum catalog age for periodic MCP rediscovery. Use a positive Go duration. The scheduler checks eligibility every 30 seconds. Manual refresh and queued list changes bypass the age check. |
| `VMCP_AUDIT_RETENTION_DAYS` | `90` | Audit events older than this are deleted; `0` keeps forever |
| `VMCP_OIDC_ISSUER` | unset | Enables SSO when set |
| `VMCP_OIDC_DISCOVERY_URL` | unset | Where to fetch the discovery document when it is not reachable at the issuer URL (containers, split-horizon). The issuer stays the public value tokens carry |
| `VMCP_OIDC_CLIENT_ID` | required with issuer | OIDC client |
| `VMCP_OIDC_CLIENT_SECRET` | empty | OIDC client secret |
| `VMCP_OIDC_REDIRECT_URL` | required with issuer | Public URL of `/auth/callback` |
| `VMCP_OIDC_PROVIDER_LOGOUT_ENABLED` | `true` | By default (`true`), redirect to the advertised provider logout endpoint after local sign-out. Set to `false` to sign out of vMCP only. |
| `VMCP_OIDC_CLAIM_TTL_SECONDS` | `900` | Positive lifetime in seconds for verified console claims, also bounded by token expiry. See [roles](SSO-and-RBAC.md). |
| `VMCP_OIDC_GROUPS_CLAIM` | `groups` | ID-token claim carrying groups or roles. Nested paths work, e.g. `realm_access.roles` (Keycloak realm roles) |
| `VMCP_OIDC_ADMIN_GROUPS`, `VMCP_OIDC_EDITOR_GROUPS`, `VMCP_OIDC_VIEWER_GROUPS` | empty | Comma-separated groups per role |

## Data plane

| Variable | Default | Meaning |
|---|---|---|
| `VMCP_DB_AUDIT_CONNS` | `0` | Data plane only. Share the pool at zero, or reserve 1–2 connections within the existing maximum for journal writes. Leave at least two general connections. |
| `VMCP_COMPOSITE_MEMORY_MIB` | `0` | Per-gateway WASM linear memory budget in MiB. Zero disables execution. See [pool sizing](composite-embedded.md). |
| `VMCP_COMPOSITE_MIN_IDLE` | `0` | Default warm instances per eligible pool. A positive target needs a positive memory budget. Restart gateways after changing either variable. |
| `VMCP_AUTH_MAX_STALE` | `30s` | Maximum age of successfully confirmed authorization configuration; positive Go duration. Stale MCP requests return 503 |
| `VMCP_DP_ADDR` | `:8080` | Listen address |
| `VMCP_ALLOWED_ORIGINS` | empty | Comma-separated exact browser origins for MCP POST/GET/DELETE, e.g. `https://agent.example`; no paths. Empty denies all supplied Origins. Native clients may omit Origin |
| `VMCP_TRUSTED_PROXIES` | empty | CIDRs of reverse proxies whose `X-Forwarded-For` is trusted (for IP allowlists and audit client IPs) |
| `VMCP_BREAKER_THRESHOLD` | `5` | Consecutive transport failures that open the circuit; `0` disables |
| `VMCP_BREAKER_COOLDOWN` | `30s` | How long an open circuit refuses calls before one probe |
| `VMCP_HEALTH_INTERVAL` | `30s` | Upstream health probe interval; `0` disables |
| `VMCP_NODE_ID` | hostname | Node name shown in health reports |
| `VMCP_REDIS_URL` | unset | Optional. Shares rate-limit counters between nodes |
| `VMCP_AGENT_OIDC_ISSUER` | unset | Enables OAuth for agents on the data plane when set. Expected `iss` claim |
| `VMCP_AGENT_OIDC_DISCOVERY_URL` | unset | OIDC discovery base URL if different from issuer (e.g. internal network) |
| `VMCP_AGENT_OIDC_AUDIENCE` | required with issuer | Mandatory expected `aud` claim for incoming agent JWTs |
| `VMCP_JWT_REVOCATION_REFRESH_INTERVAL` | `1m` | Positive Go duration between per-pod JWT denylist reads when agent OAuth is enabled. Starts empty and retains the last successful list on errors. See [security operations](SECURITY_OPERATIONS.md). |
| `VMCP_AGENT_OIDC_SCOPES` | unset | Comma-separated OAuth scopes advertised by protected virtual servers, e.g. `openid,mcp.read`. Does not enforce scopes. |
| `VMCP_AGENT_OIDC_ALGS` | `RS256,ES256` | Allowed JWT signing algorithms (asymmetric only) |
| `VMCP_PUBLIC_URL` | unset | Canonical public base URL of the data plane (e.g. `https://gateway.example.com`). Used for RFC 9728 protected resource metadata |

## Health endpoints

Both services expose `GET /healthz` (liveness) and `GET /readyz`. Control-plane readiness checks the database. Data-plane readiness reports authorization freshness and fails on expired confirmation, unavailable audit writes, or a strict Redis quota dependency. Draining planes report unready. See [Authorization consistency](AUTHORIZATION_CONSISTENCY.md).

## Tests only

`VMCP_TEST_DATABASE_URL`, `VMCP_TEST_REDIS_URL`: see [Development](../maintainer/Development.md).

## MCP network policy

Set the same egress policy on both services and restart after changes. See [MCP network security](MCP_NETWORK_SECURITY.md) for defaults, private-network examples, disabled redirects/proxies, TLS behavior and deployment compatibility. For the default session protocol, MCP POST requires `Content-Type: application/json` and `Accept: application/json, text/event-stream`; GET requires `Accept: text/event-stream` and opens an authenticated, session-scoped SSE stream when durable delivery is enabled.

## Audit durability

Data-plane `/audit-status` and authenticated control-plane `/api/v1/audit-status` expose failure counters and incomplete operations. Read [Audit durability](AUDIT_DURABILITY.md) before choosing relax or strict mode.

### Resource and drain limits

`VMCP_DRAIN_TIMEOUT` defaults to `75s` and accepts `65s`–`2m`. On SIGTERM the
 data plane rejects new admissions and readiness returns 503, while admitted
 requests retain live snapshot and audit services. After HTTP drain (or forced
 connection closure plus a six-second outcome-write allowance), local upstream
 sessions retire, background producers stop, audit buffers flush, and pools close.
 Compose grants 105 seconds; increase that when increasing the drain timeout
 (allow at least another 15 seconds for cancellation and audit flushing).
 A killed process can leave durable incomplete admissions; recovery evidence
 remains available. Shutdown does not revoke sessions stored for other nodes.

Each data-plane pod defaults to 1,024 concurrent admissions, 128 per virtual server
and 16 per principal. **Settings → Runtime protection** lets a
platform operator change these values through `/api/v1/admission-settings` with
`admission.read` / `admission.update` tenant permissions. The total must be 1–65,536;
server/principal limits must be positive and no greater than total. Saving requires
the current revision; conflicting edits return 409. Configuration snapshots carry
changes to each pod without request-path settings queries. Lower limits reject new
admissions until existing work drains; they do not cancel running work.

Counters include initialization, body reading, GET streams and detached tool work;
saturation returns 429. Anonymous identities are separated by the existing client-IP
resolver when available. Each replica has an independent budget, so replicas and
rolling surge increase aggregate capacity. These are overload guards, not global
quotas. PostgreSQL retains operation IDs, fencing, leases, replay and durable audit,
but no capacity count or capacity advisory lock. Redis is not required for admission.
Session cache capacity remains fixed at 10,000.
Request bodies and JSON response writes have ten-second deadlines.
Upstream JSON responses and assembled SSE data frames are limited to 10 MiB;
discovery stops at 100 pages or 10,000 tools and rejects repeated/oversized
cursors. Health probes run at most 16 concurrently. OAuth source caching retains
at most 1,024 entries and failed token fetches back off for one second. Cache
turnover may refetch credentials; no secret is used as a telemetry label.

Non-idempotent tool calls never automatically replay a session-expiry response
or HTTP 401. A subsequent client request may reconnect/refresh; clients must
resolve uncertain side effects before retrying. Read-only/idempotent annotations
permit bounded replay and are trusted upstream declarations, not a proof of
idempotency. Caller cancellation and IdP failures do not trip upstream breakers.


## Pool, telemetry, identity and operational services

| Variable | Default | Meaning |
|---|---|---|
| `VMCP_DB_MAX_CONNS`, `VMCP_DB_MIN_CONNS` | `16`, `2` | Request pool size per plane; account for every replica |
| `VMCP_DB_ACQUIRE_TIMEOUT` | `2s` | Pool acquisition deadline |
| `VMCP_DB_LISTENER_URL` | database URL | Direct/session-pooling PostgreSQL endpoint for persistent LISTEN; transaction pooling is unsuitable |
| `VMCP_SKIP_MIGRATIONS` | `false` | Control plane checks the schema instead of migrating; run `cmd/migrate` first |
| `VMCP_TENANT_ID` | `default` | Dedicated database deployment identity, consistent on planes and operational commands |
| `VMCP_REDIS_FAILURE_POLICY` | `local` | Per-node fallback (`local`) or quota denial/readiness failure (`strict`) on Redis outage |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Collector endpoint URL for metrics, logs and traces |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `http/protobuf` | Transport for all enabled signals. Use `grpc` for an OTLP/gRPC receiver |
| `OTEL_EXPORTER_OTLP_{METRICS,LOGS,TRACES}_PROTOCOL` | common protocol | Override the transport for one signal |
| `OTEL_EXPORTER_OTLP_{METRICS,LOGS,TRACES}_ENDPOINT` | unset | Full endpoint URL for the selected signal |
| `VMCP_OTEL_ENABLED` | unset | Legacy trace enable flag. Explicit false disables remote telemetry |
| `VMCP_TRACE_PROPAGATION` | `enabled` | Send W3C traceparent to guarded upstreams (`enabled` or `disabled`) |
| `VMCP_OTEL_SAMPLE_RATIO` | `1.0` | Local trace sampling ratio, 0–1 |
| `VMCP_KEY_ID` | `primary` | Primary encryption key ID |
| `VMCP_DECRYPT_KEYS` | unset | JSON recovery-key map for reader-first rotation |
| `VMCP_CIPHERTEXT_WRITE_VERSION` | `v1` | `v1` bound envelope, or transitional `legacy` during reader-first rollout |
| `VMCP_AUDIT_EXPORT_DATABASE_URL`, `VMCP_AUDIT_EXPORT_CONSUMER`, `VMCP_AUDIT_EXPORT_URL` | required by exporter | Separate exporter pool, stable consumer name and HTTPS sink |

See [observability](OBSERVABILITY.md) for pool/tracing constraints and OTel variables,
[security operations](SECURITY_OPERATIONS.md) for rotation/identity containment,
[audit operations](AUDIT_OPERATIONS.md) for export/retention roles, and
[tenant operations](TENANT_OPERATIONS.md) for router variables.
The [manual stack](../benchmark/README.md) supplies an explicit local configuration.

## Independent audit exporter processes

HTTPS, Kafka and RabbitMQ exporters use their own database connection pools and
configuration. See [all exporter variables and deployment examples](AUDIT_EXPORTERS.md).
No broker configuration is required by the control plane or data plane.

## Optional Omni MCP process

Omni has no database or master-key credentials. Its internal bridge, embedding
provider, refresh, rate limit, proxy and OAuth settings are listed in the
[complete Omni environment reference](Omni-MCP-Installation.md#environment-variables).

For model API compatibility, vector sizes and provider authentication (including
on-prem services without API keys), see [Omni embedding models](Omni-MCP-Embedding.md).

Optional rerank model settings and separate query-level/per-tool score policies
are documented in [Omni reranking and calibration](Omni-MCP-Reranking.md).
