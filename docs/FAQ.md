# FAQ and troubleshooting

## Which upstream transports does vMCP support?
Native MCP servers use Streamable HTTP or legacy HTTP+SSE. vMCP does not
launch stdio processes. You can also [map REST operations](REST-Operations.md)
and [compose them in WASM](Composite-REST.md).

## Resources and prompts?
Curated resources, templates and prompts are supported with explicit selections, aliases, namespace validation, completion and subscription grants. See [catalog contract](MCP_CATALOGS.md).

## Do I need Redis?
No. Redis only makes rate limits global across nodes ([Rate limits](Rate-Limits.md)). PostgreSQL stores shared durable state. Connections, compiled modules and instance pools stay local.

## A tool I selected does not show up
Check, in order: the upstream is enabled and healthy; the tool still exists after a refresh (orphaned selections are not
served); the [policy](Tool-Policies.md) does not block it (`read_only` needs an operator read-only classification); the exposed
name is unique.

## 401/403 from the data plane
- For **agent keys**: the virtual server requires auth (`authRequired`), the key does not list that virtual server, it expired or was revoked, or your IP is outside `ipAllowlist` (behind a proxy, set `VMCP_TRUSTED_PROXIES`).
- For **OAuth JWTs**: check `WWW-Authenticate` header. 401 indicates a missing or expired/invalid token (must be an asymmetric JWT with `aud` matching `VMCP_AGENT_OIDC_AUDIENCE`). 403 indicates no identity binding matched the token's claims, or the matching binding does not authorize this virtual server or client IP.

## 429 Too Many Requests
A [rate limit](Rate-Limits.md) was hit; honour `Retry-After`. Without Redis each node counts separately.

## Upstream calls fail with "circuit open"
The [circuit breaker](Resilience-and-HA.md) saw repeated transport failures. It probes again after the cooldown; check
the upstream's health in the UI or `GET /api/v1/upstreams`. Note that OAuth token acquisition failures (IdP down or invalid client credentials) do not count toward circuit breaker failure thresholds.

## TLS errors
See the table in [Upstream TLS](Upstream-TLS.md).

## The data plane did not pick up my change
It reloads via PostgreSQL `LISTEN/NOTIFY`. Check data-plane logs and that it uses the same database as the control plane.

## Stored secrets stopped working
`VMCP_MASTER_KEY` differs from the key that encrypted them (both services must share it).

## Browser verification fails, but a native client works

Check the configured public gateway URL and use HTTPS for both the UI and gateway
when the UI is served over HTTPS. For separate origins, the data-plane origin
allowlist and the reverse proxy's CORS responses must both permit the exact UI
origin. The gateway does not add CORS headers itself. See
[browser verification setup](Connections-and-Setup.md#deliberate-browser-verification).

## Internal upstream connections are denied

Grant the upstream's actual private IP/subnet with `VMCP_EGRESS_ALLOW_CIDRS` on
both planes and restart them. A hostname allowlist alone does not authorize a
private address. Container `localhost` points to that container, not your host.
Use the final endpoint URL; redirects are rejected. See [Network security](MCP_NETWORK_SECURITY.md).

## I created an agent key, but the server still allows anonymous access

Edit the virtual server and enable authentication required. Issuing a key does
not change `authRequired:false`. Also check that the key grants access to the
intended virtual server. See [Authentication](Agent-Keys-and-Authentication.md).

## Why is the composite operation list empty?

Check [binding eligibility](Composite-REST.md#when-an-operation-is-missing).
The REST read-only flag is inherited unless overridden. Check ownership,
permissions and effective invocation policy on each missing source.

## Why is the gateway ready while a composite tool is missing?

Inspect the composite section of `/readyz` on **each replica**. Check the
pod memory budget, version availability, dependency changes and pending
reasons. See [pool operations](composite-embedded.md#operations).

## Why are there more audit records than calls?

The [timeline](Audit-Log.md#investigate-one-call) groups linked operations.
Admissions, outcomes and dependency steps are separate records. A missing
outcome warrants investigation before retrying a write.

## Can I reuse my v2 database?

No. Keep the original instance and keys. Follow the
[v3 installation procedure](Deployment.md#v3-installation-boundary).

## Known limitations

- Default protocol is 2025-06-18. Optional 2026-07-28 support covers synchronous tools and published Virtual Server resources and prompts. See [protocol scope](MCP_PROTOCOL_CONTRACT.md).
- Resource update hints can be missed during physical watcher reconnection; durable gateway replay does not make upstream events exactly once.
- Unsafe calls with ambiguous outcomes are not automatically repeated.
- Circuit-breaker state and local fallback rate limits are per node; shared strict rate limits require Redis.
- Regex masking does not guarantee privacy or prompt-injection prevention. Binary content is denied when inspection is required.
- JWT early revocation uses exact-token digests; arbitrary opaque tokens/introspection are unsupported.
- Tenant isolation uses dedicated plane/database deployments; shared-schema tenant switching is excluded.
- Production HA, restore, workload scaling and compliance gates require operator evidence. See [deployment](PRODUCTION_DEPLOYMENT.md).
