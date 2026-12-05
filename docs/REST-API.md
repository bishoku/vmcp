# REST API and GitOps

The contract is [`api/openapi.yaml`](https://github.com/bishoku/vmcp/blob/main/api/openapi.yaml) (OpenAPI 3.1). Base path
`/api/v1`, authenticated with `Authorization: Bearer <admin token>` (or an SSO cookie from the UI).

## Conventions

- Resources are addressed by **slug**: `/upstreams/{slug}`, `/virtual-servers/{slug}`, `/agent-keys/{slug}`.
- `PUT` is an idempotent create-or-replace; `POST` on the collection creates (409 if it exists); `PATCH` is a JSON merge patch.
- Optimistic concurrency: reads return an `ETag`; send `If-Match` on writes to avoid lost updates (`412` on mismatch).
- Errors are `application/problem+json` with stable `code`s and per-field `errors[]` (JSON-pointer `field`s).
- Lists use cursor paging: `?limit=` and `?cursor=`, with `nextCursor` in the response.
- Secrets are write-only and appear once at creation: upstream headers and client keys never, agent/admin keys only in the
  creation or rotation response.

## Composite plugin catalog (v3 development)

Platform administrators can register a CLI package in a fresh v3 installation.
Registration stores the package and desired settings. Tool publication, worker
activation and GitOps import/export of plugins are still pending.

```sh
curl --fail-with-body -H "Authorization: Bearer $VMCP_ADMIN_TOKEN" \
  -F 'metadata={"repository":"https://git.example.org/team/customer","scope":"team","team":"support"};type=application/json' \
  -F 'package=@plugin.vmcp;type=application/octet-stream' \
  "$VMCP_URL/api/v1/plugins"
```

Use `"scope":"tenant"` and omit `team` for tenant-wide availability. Team scope
follows upstream ownership. Upload the original file (up to 16 MiB). The HTTPS
repository link is declared by the administrator and is never fetched. Omit
credentials, query strings and fragments. The server validates the package
without executing the uploaded code. Only upload code from trusted authors.

- `GET /plugins` returns metadata and suggested defaults. Uploads start enabled
  and isolated unless explicit execution settings select pooling.
- `GET /plugins/{id}` uses the UUID returned by upload. Retain the response ETag.
- `PUT /plugins/{id}` requires that ETag in `If-Match` and a full document with
  `scope`, optional `team`, `enabled` and `settings`. To set limits during upload,
  include the same settings object in metadata. Pooled execution requires the
  unsigned source check declaration, pool limits and explicit shared-state
  acceptance. A pooled instance may retain previous callers' data.
- `GET /plugins/{id}/changes` returns up to 50 revisions, newest first. Pass the
  oldest revision as `?before=N` for earlier entries. The settings revision tracks
  desired configuration. It does not attest that workers have restarted.

A `c1` package exposes one or more named tools. Each entry in `tools` declares
its own schemas and logical dependencies. The output schema describes the MCP
object containing `result`. The package-level dependency list is a summary only.
An enabled version with named tools has `bindingEligible: true`. Legacy `c0`
uploads remain visible to admins with an empty tool list and cannot be selected.

Upstream editors with read and connection update permission can call
`GET /upstreams/{slug}/plugin-options`. Each item contains the version ID,
name, version, digest (`sha256`) and tools. The upstream owner determines team
scope. Listing does not grant access to any provider or publish a tool.

## Endpoint overview

| Area | Endpoints |
|---|---|
| Info | `GET /info`, `GET /me` |
| Upstreams | CRUD on `/upstreams` (with optional `auth` block for OAuth client credentials), `GET /upstreams/{slug}/tools`, `POST /upstreams/{slug}/refresh-tools`, `POST /connection-tests` |
| Virtual servers | CRUD on `/virtual-servers` |
| Identity bindings | CRUD on `/identity-bindings`, dry-run `POST /identity-bindings/evaluate` |
| Agent keys | CRUD on `/agent-keys`, `POST .../rotate`, `POST .../revoke` |
| Admin tokens | CRUD on `/admin-tokens`, `POST .../rotate`, `POST .../revoke` |
| Revocations | `POST /revocations/jwts`, `POST /revocations/sessions` |
| Audit | `GET /audit-events`, `GET /audit-status` |
| Declarative | `GET /export`, `POST /apply` |

## Export and apply (GitOps)

`GET /api/v1/export` returns upstreams, virtual servers, and identity bindings as one document, without any secret values (headers, client keys, and OAuth client secrets are omitted). `POST /api/v1/apply`
loads such a document atomically in one transaction:

| Query | Effect |
|---|---|
| `dryRun=true` | Validate and report what would change, then roll back |
| `prune=true` | Delete upstreams, virtual servers, and identity bindings missing from the document (if `bindings` is provided) |
| `refreshTools=false` | Skip fetching tool schemas of new or changed upstreams (default `true`) |

The response lists each resource with `created`, `updated` or `unchanged`. A typical flow keeps the exported document in
Git and applies it from CI; secrets (upstream headers, client keys) are set separately through the API.

## Calling the data plane

Not part of `/api/v1`: MCP clients speak Streamable HTTP to
`/mcp/v1/virtual/{slug}` with `Authorization: Bearer <agent-key>` or an IdP-issued JWT.
See [Agent keys](Agent-Keys-and-Authentication.md) and [OAuth for agents](OAuth-for-Agents.md). RFC 9728 discovery is served at `/.well-known/oauth-protected-resource/mcp/v1/virtual/{slug}`.

## Download the API specification

Settings → **Control plane API** offers JSON and YAML downloads matching the deployed server. Both endpoints use the same bearer-token or SSO-cookie authentication as the rest of the API and are available to all roles:

- `GET /api/v1/openapi.json`
- `GET /api/v1/openapi.yaml`

For maintainers: after editing `api/openapi.yaml`, run `cd web && npm run generate:api` to refresh the embedded assets. `npm run validate:api` checks that both formats match the source.
