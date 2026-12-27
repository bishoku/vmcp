<div align="center">

# vMCP

**An open-source gateway for the Model Context Protocol.**

Give agents one MCP endpoint for selected tools, resources and prompts.
Connect HTTP MCP servers, turn REST operations into tools or combine several
REST calls in a WebAssembly plugin. Keep provider credentials in the gateway.

[![CI](https://github.com/bishoku/vmcp/actions/workflows/ci.yml/badge.svg)](https://github.com/bishoku/vmcp/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

</div>

> **v3 requires a fresh PostgreSQL database.** Keep existing
> v2 deployments on their matching binaries and database. Read the
> [installation boundary](docs/Deployment.md#v3-installation-boundary) before deploying v3. See the
> [v3.0.0 release notes](release-notes/v3.0.0.md) for breaking changes and rollback.

## What an agent sees

For example, a support agent can call `customer_summary` without access to the
underlying billing tools. You choose what to publish on a **virtual server**,
who can connect and which policies apply. Several virtual servers can reuse
the same upstream with different names, permissions and limits.

```mermaid
flowchart LR
    A["Agent"] --> V["Virtual server"]
    V --> M["HTTP MCP server"]
    V --> R["REST operation"]
    V --> C["Composite tool in the gateway"]
    C --> X["Customers API"]
    C --> Y["Billing API"]
```

Use [Omni MCP](docs/Omni-MCP.md) when clients need to search across published
servers. Invocation still goes through the data plane with the caller's access.
See [architecture](docs/Architecture.md) for deployment and trust boundaries.

## Try it locally

With Docker Compose, internet access and 6–8 GiB available, run this from
the checkout that matches these docs. Use a fresh demo database for v3.

```sh
docker compose -f benchmark/compose.yaml up -d --build
```

Open [the console](http://localhost:3300) with the local token
`demo-admin-token`. Keep the demo private. Its credentials are public.
[Publish your first tool](docs/Getting-Started.md) and verify it with an agent key.

## Choose a guide

| Goal | Start here |
|---|---|
| Connect existing services | [Upstream types](docs/Upstreams.md) · [REST operations](docs/REST-Operations.md) |
| Combine REST calls in one tool | [Composite REST walkthrough](docs/Composite-REST.md) · [Go SDK and CLI](https://github.com/bishoku/vmcp-tools/releases/tag/cli/v1.1.0) |
| Control what agents can use | [Virtual servers](docs/Virtual-Servers.md) · [Agent access](docs/Agent-Keys-and-Authentication.md) · [Invocation security](docs/Invocation-Security.md) |
| Investigate a call | [Audit timeline](docs/Audit-Log.md) · [Metrics and traces](docs/OBSERVABILITY.md) |
| Install or operate | [Docker and Kubernetes](docs/Deployment.md) · [Production checklist](docs/PRODUCTION_DEPLOYMENT.md) |
| Automate configuration | [REST API and GitOps](docs/REST-API.md) · [OpenAPI](api/openapi.yaml) |

The [documentation index](docs/Home.md) matches this checkout. The
[public wiki](https://github.com/bishoku/vmcp/wiki) follows `main`.
For an older release, read `docs/` at its tag.

## Status and limits

Clients use Streamable HTTP. The default revision is **2025-06-18**.
[Optional 2026-07-28 support](docs/MCP_PROTOCOL_CONTRACT.md) covers synchronous
tool discovery and calls, plus published Virtual Server resources and prompts.
vMCP does not launch stdio servers.

Audit defaults to asynchronous **relax** mode. Choose
[strict admission](docs/AUDIT_DURABILITY.md) when protected dispatch must wait
for a durable record. Review [masking](docs/PII-Masking.md) before capturing bodies.

vMCP is **Beta / development**. APIs may change. There is no declared production
SLA or compliance certification. Production use requires deployment-specific
load, failover, backup/restore and security validation described in the
[production guide](docs/PRODUCTION_DEPLOYMENT.md).

PII masking is configurable regex inspection, not a guarantee against data leaks
or prompt injection. Ambiguous side-effecting operations must be reconciled before
retrying. Tenant isolation uses dedicated plane/database deployments.
See [known limitations](docs/FAQ.md#known-limitations).

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) for development, CI and wiki publishing.
[Maintainer documentation](maintainer/README.md) covers release publishing,
implementation history and the production readiness backlog.
Report vulnerabilities as described in [SECURITY.md](SECURITY.md).
Participation follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

[Apache-2.0](LICENSE). Copyright 2026 Barış Oku.
