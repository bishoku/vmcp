# Architecture

The control plane manages configuration. Each data-plane replica serves
agent traffic using a local snapshot. PostgreSQL stores durable shared state.
A virtual server is a named publication inside the gateway. Creating one
does not start another process.

```mermaid
flowchart TB
    Admin["Console or automation"] --> CP["Control plane"]
    Agent["MCP client"] --> DP["Data plane replicas"]
    Agent -.-> Omni["Optional Omni discovery"]
    Omni -->|Caller context| DP
    CP --> DB[("PostgreSQL")]
    DB -->|Configuration revisions| DP
    DP -->|Sessions, delivery and audit| DB
    DP -.-> Redis[("Optional shared rate counters")]
    DP --> MCP["HTTP MCP upstreams"]
    DP --> REST["REST executor"]
    DP --> WASM["Embedded WASM pools"]
    WASM -->|Bound operations| REST
    REST --> HTTP["REST providers"]
    DB --> Export["Independent exporters"]
    Export --> Sink["HTTPS, Kafka or RabbitMQ"]
```

## Choose the right boundary

| Decision | Where it belongs |
|---|---|
| Who can edit a provider? | [Console roles and scoped grants](SSO-and-RBAC.md) |
| Which credentials reach the provider? | [Upstream connection](Upstreams.md), including [service OAuth](Upstream-OAuth.md) |
| Which tools can a client discover? | [Virtual server selections](Virtual-Servers.md), caller access and policy |
| Does an invocation require approval? | [Invocation security](Invocation-Security.md) |
| Can direct and composite traffic share a limit? | [REST target quotas](Rate-Limits.md) |
| Must admission survive a gateway crash? | [Audit durability](AUDIT_DURABILITY.md) |

## Components

| Component | Responsibility |
|---|---|
| Control plane | OpenAPI REST management, tokens/OIDC roles, curated tools/catalog discovery, GitOps and administrative audit |
| Data plane | Streamable HTTP, optional session SSE, principal/session authorization, policy/PII/quotas, upstream calls, bidirectional delivery and embedded composite execution |
| Web UI | React/Vite/Tailwind management, selection editors, ETag conflicts, audit queries and GitOps |
| PostgreSQL | Configuration/revisions, session truth, delivery leases/encrypted replay, audit/receipts/holds and health; required availability dependency |
| Redis | Optional shared quota counters; local fallback or strict denial is an explicit operator choice |
| Operational commands | Coordinated migrations, restartable secret rotation, separate HTTPS, Kafka and RabbitMQ audit exporters |
| Optional Omni MCP | Searches published tools and routes invocation through the data plane with the original caller context |
| Optional router | Exact-host routing of dedicated tenant deployments |

## Configuration and sessions

Configuration writes bump a PostgreSQL revision. LISTEN/NOTIFY wakes snapshot
rebuilds; polling confirms freshness and recovers missed hints. Failed refreshes
retain the last snapshot but do not indefinitely renew authorization: stale nodes
fail closed. Operational rows do not trigger configuration reloads.

For session-based clients, owners and initialization state live in PostgreSQL. Physical upstream
connections and caches remain local and are opened lazily; configuration/credential
fingerprints retire stale connections. Any gateway node can resolve a downstream
session. Shared fenced operation/event/reply records support SSE replay and routed
client requests without requiring load-balancer affinity. Physical connection state
and ambiguous external effects do not migrate or become exactly once.

## Protected request flow

1. Validate ingress, authenticate the principal and resolve session ownership against fresh configuration.
2. Enforce selected-object access, quotas, policy and configured privacy/approval checks.
3. Apply the configured audit guarantee. Default relax queues evidence in memory.
   Strict waits for durable admission before protected dispatch. Administrative
   mutations and their audit record share a transaction in strict mode.
4. Dispatch a native MCP request, map a REST operation or lease a WASM instance.
   A [composite tool](Composite-REST.md) calls only its bound REST operations.
   Multiple steps may run concurrently. Each uses the shared provider quota.
5. Apply output controls and record the outcome. A missing outcome cannot
   establish whether a provider acted. Reconcile before retrying.

A warm stateless request can authorize from the confirmed snapshot without a
per-call configuration query. Shared session checks, strict admission, delivery
and background audit persistence have different database costs. See
[freshness and revocation](AUTHORIZATION_CONSISTENCY.md) and the
[protocol matrix](MCP_PROTOCOL_CONTRACT.md).

Some catalog rejection paths still lack equivalent decision audit coverage; see the
[production roadmap](../maintainer/Production-Roadmap.md).

## Scope and deployment

Tools, resources/templates and prompts are explicitly curated. Native MCP upstreams use
Streamable HTTP or legacy HTTP+SSE. Hosted tenants use
separate databases, processes, credentials and keys; internal SQL still selects
the dedicated database's `default` configuration row. Shared-schema tenant switching
and RLS are not implemented. See [tenant boundaries](TENANT_OPERATIONS.md),
[delivery](MCP_DELIVERY.md), [client negotiation](MCP_CLIENT_FEATURES.md) and
[the runnable multi-node demo](../benchmark/README.md).
