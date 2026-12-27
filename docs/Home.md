# vMCP documentation

Start with the task you want to complete. A virtual server is the endpoint an
agent connects to. An upstream supplies capabilities you can publish there.

> **Version boundary** — These pages describe the v3 source tree. Use a fresh
> PostgreSQL database. For v2, open the matching [release tag](https://github.com/bishoku/vmcp/tags)
> and read its `docs/` directory. See [cutover and recovery](Deployment.md#v3-installation-boundary).

| If you are… | Follow this path |
|---|---|
| Trying vMCP | [Run the demo](Getting-Started.md) → [connect a client](Connections-and-Setup.md) |
| Publishing an API | [Map one REST operation](REST-Operations.md) or [combine several](Composite-REST.md) → [select tools](Virtual-Servers.md) |
| Granting access | [Set ownership](Teams-and-Projects.md) → [grant agent access](Agent-Keys-and-Authentication.md) → [test policies](Tool-Policies.md) |
| Operating a gateway | [Install](Deployment.md) → [choose audit guarantees](AUDIT_DURABILITY.md) → [monitor](OBSERVABILITY.md) |
| Debugging a call | [Find its operation](Audit-Log.md) → [check readiness and permissions](FAQ.md) |


## Start here

- [First tool and client](Getting-Started.md)
- [Connect a client](Connections-and-Setup.md)
- [Architecture](Architecture.md)
- [Troubleshooting](FAQ.md)

## Publish tools and content

- [Choose an upstream](Upstreams.md)
- [Map a REST operation](REST-Operations.md)
- [Mock a REST provider](Mock-Upstreams.md)
- [Combine REST calls](Composite-REST.md)
- [Build a Composite REST plugin](Composite-REST-Developer-Guide.md)
- [Compose a virtual server](Virtual-Servers.md)
- [Resources and prompts](MCP_CATALOGS.md)
- [Search across servers](Omni-MCP.md)
- [Inspect VMCP with management agents](Management-MCP.md)

## Manage access

- [Agent keys](Agent-Keys-and-Authentication.md)
- [Agent OAuth](OAuth-for-Agents.md)
- [Console SSO and roles](SSO-and-RBAC.md)
- [Teams and approvals](Teams-and-Projects.md)
- [Tool policies](Tool-Policies.md)
- [Invocation security](Invocation-Security.md)
- [Approval service adapters](Invocation-Service-Adapters.md)
- [Rate limits](Rate-Limits.md)
- [PII masking](PII-Masking.md)

## Investigate and retain evidence

- [Read an audit trace](Audit-Log.md)
- [Correlate conversations](Audit-Conversation-Correlation.md)
- [Choose audit durability](AUDIT_DURABILITY.md)
- [Operate the journal](AUDIT_OPERATIONS.md)
- [Export events](AUDIT_EXPORTERS.md)
- [Metrics and traces](OBSERVABILITY.md)

## Install and scale

- [Installation options](Deployment.md)
- [Release packages](Release-Installation.md)
- [Kubernetes sandbox](HELM_QUICKSTART.md)
- [Kustomize and Argo CD](Kustomize-Installation.md)
- [Managed certificates for outbound TLS](Managed-Certificates.md)
- [Production checklist](PRODUCTION_DEPLOYMENT.md)
- [Availability and recovery](Resilience-and-HA.md)
- [WASM pools and rollout](composite-embedded.md)
- [Dedicated tenants](TENANT_OPERATIONS.md)

## Secure connections

- [Security](Security.md)
- [Network boundaries](MCP_NETWORK_SECURITY.md)
- [Provider TLS and mTLS](Upstream-TLS.md)
- [Provider OAuth](Upstream-OAuth.md)
- [Keys and security operations](SECURITY_OPERATIONS.md)
- [Revocation and freshness](AUTHORIZATION_CONSISTENCY.md)

## Integrate discovery

- [Deploy Omni](Omni-MCP-Installation.md)
- [Embedding models](Omni-MCP-Embedding.md)
- [Reranking](Omni-MCP-Reranking.md)
- [OpenShift AI](OpenShift-AI-Integration.md)

## Reference

- [Configuration reference](Configuration.md)
- [Management API and GitOps](REST-API.md)
- [Protocol versions](MCP_PROTOCOL_CONTRACT.md)
- [Streams and replay](MCP_DELIVERY.md)
- [Client features](MCP_CLIENT_FEATURES.md)
- [Control-plane SQL](CONTROL_PLANE_SQL.md)

## Source and contributions

See the [OpenAPI contract](../api/openapi.yaml), [contributing guide](../CONTRIBUTING.md)
and [maintainer guides](../maintainer/README.md).
