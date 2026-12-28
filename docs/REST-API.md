# REST API and GitOps

[Endpoints](#endpoint-overview) · [OpenAPI](#download-the-api-specification) · [GitOps](#export-and-apply-gitops) · [Plugins](#composite-plugin-catalog) · [Composite bindings](#composite-rest-publication) · [REST quotas](#rest-target-quotas)

The contract is [`api/openapi.yaml`](../api/openapi.yaml) (OpenAPI 3.1). Base path
`/api/v1`, authenticated with `Authorization: Bearer <admin token>` (or an SSO cookie from the UI).

For a running installation, download its [served contract](#download-the-api-specification).
Match requests to the operations and schemas served by your deployment.

## Conventions

- Many resources are addressed by **slug**: `/upstreams/{slug}`, `/virtual-servers/{slug}`, `/agent-keys/{slug}`.
- Check the operation contract before writing. Some updates require a saved revision, an existing identifier or a complete document.
- Optimistic concurrency: reads return an `ETag`; send `If-Match` on writes to avoid lost updates (`412` on mismatch).
- Errors are `application/problem+json` with stable `code`s and per-field `errors[]` (JSON-pointer `field`s).
- Lists use cursor paging: `?limit=` and `?cursor=`, with `nextCursor` in the response.
- Secrets are write-only and appear once at creation: upstream headers and client keys never, agent/admin keys only in the
  creation or rotation response.

## Discover upstream metadata requirements

With `tool_catalog.read`, send 1–500 selections to the read-only
`POST /api/v1/tool-catalog/metadata-requirements` endpoint.

```json
{"tools":[{"upstream":"summary","tool":"account"}]}
```

The response groups active `vmcp/internal` fields by REST target, including mock REST
and pinned dependencies of the selected composite operations. Repeated targets appear once.
Disabled or unknown selections are omitted. The response excludes configured values,
headers, bearer settings and connection details.

```json
{"items":[{"target":"ledger","fields":[{"name":"channel","required":true}]}]}
```

## Composite plugin catalog

For the console workflow and a working example, see [Composite REST](Composite-REST.md).

Platform administrators can register a CLI package in a fresh v3 installation.
Open **Upstreams → Manage plugins → Upload plugin**. Select the CLI package,
provide its HTTPS repository URL and choose tenant or team visibility.
**View version** shows the requested limits, change history and affected
tools, including virtual server aliases. Use **Edit settings** to change availability or limits. See [gateway readiness](composite-embedded.md)
for live execution status. GitOps import/export of packages remains pending.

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
If another ingress fronts the console, allow 17 MiB request bodies on
`/api/v1/plugins` for the package and multipart overhead.

- `GET /plugins` returns metadata, suggested defaults and saved consumers in `uses`. Uploads start enabled
  and use the returned defaults when metadata omits `settings`.
- `GET /plugins/{id}` uses the UUID returned by upload. Retain the response ETag.
- `PUT /plugins/{id}` requires that ETag in `If-Match` and a full document with
  `scope`, optional `team`, `enabled` and `settings`. The same settings object
  can be supplied at upload. Every version uses dynamic pools. Remove the old
  `mode`, `acceptSharedState`, `pool.instances` and `pool.waiting` fields.
  They now fail validation. See [pool settings](composite-embedded.md#pool-settings)
  for the limits, inheritance and memory calculation.
- `DELETE /plugins/{id}` requires the current ETag in `If-Match`. In the web console,
  open **Manage plugins → View version → Delete version**. Any saved upstream
  reference, including a disabled one, blocks deletion (409). Success (204)
  permanently removes this version and its settings history. Audit events remain.
  Package bytes are removed when the last version using them is deleted.
- `GET /plugins/{id}/changes` returns up to 50 revisions, newest first. Pass the
  oldest revision as `?before=N` for earlier entries. The settings revision tracks
  desired configuration. Check each gateway for readiness after a change.

A `c1` package exposes one or more named tools. Each entry in `tools` declares
its own schemas and logical dependencies. The output schema describes the MCP
object containing `result`. The package-level dependency list is a summary only.
An enabled version with named tools has `bindingEligible: true`. New uploads
require ABI `c1`, the unsigned `go-stateless-c0` source declaration and a
`vmcp_reset() i32` export. The API returns 422 for incompatible packages.
Update the SDK entry points and rebuild a new version with `vmcp-tools composite-rest build`.
Upload validates signatures without running guest code. Each gateway tests
reset before publication. The declaration does not establish provenance.

Upstream editors with read and connection update permission can call
`GET /upstreams/{slug}/plugin-options`. Each item contains the version ID,
name, version, digest (`sha256`) and tools. The upstream owner determines team
scope. Add `?targets=true` to either options endpoint to include permitted REST
operations grouped by provider. Saving rechecks each selection under the
configuration lock.

## Composite REST publication

New composite upstreams start disabled. Saving one records the exact package version,
the selected subset of tools and the REST operation for each logical dependency.
In **Upstreams → Add composite REST**, choose the owner and version, select
tools and map every dependency. After saving, enable the upstream and select
tools on a virtual server. Use **Edit upstream** to review mappings or change
**Enabled**. Save prompts for confirmation when availability changes. If both
change, disabling happens before saving mappings and enabling happens afterward.
Each write checks the saved revision. A partial failure keeps the remaining
draft and reports which change succeeded. **Refresh** reads configuration again. The equivalent API workflow follows.

1. Call `GET /composite-options?ownerTeam=crm` before creation. Omit the team for
   a tenant-wide composite. Use `GET /upstreams/{slug}/plugin-options` when editing.
2. Send the selected version ID and a complete definition to
   `POST /composite-upstreams`. For example, the following package uses the same
   logical name in two different tools. Substitute a real ID and match the
   dependencies declared by that package.

```json
{
  "slug": "customer-services",
  "name": "Customer services",
  "ownerTeam": "crm",
  "pluginId": "ba36324b-18f4-4e46-acb2-4778243d5977",
  "tools": [
    {
      "name": "account",
      "bindings": [
        { "dependency": "customer", "upstream": "crm-api", "operation": "lookup" }
      ]
    },
    {
      "name": "overview",
      "bindings": [
        { "dependency": "customer", "upstream": "crm-api", "operation": "summary" },
        { "dependency": "orders", "upstream": "orders-api", "operation": "list" }
      ]
    }
  ]
}
```

3. Read `GET /composite-upstreams/customer-services`. The response contains
   `definition`, the draft revision in `version`, and the package `sha256`.
   Retain the ETag. For replacement, send only the edited `definition` to
   `PUT /composite-upstreams/customer-services` with that ETag in `If-Match`.
   Keep the slug and owner. Each successful replacement pins the current
   contracts again and removes omitted tools. Missing or stale versions return
   428 or 412 respectively. A failed save preserves the previous definition.
4. Send `PATCH /upstreams/customer-services` with `{"enabled":true}` and the
   current ETag. This requires activation permission. Select the saved tools
   on a virtual server and optionally assign aliases. Set `enabled` to false
   to withdraw all its tools. Other composite fields use the dedicated API.
5. Delete through `DELETE /upstreams/customer-services`. Remove or replace
   references before deleting a provider, even with `force=true`. Composite sources are
   excluded from declarative export and prune. Provision them before importing servers that reference them.

Creating or replacing requires the corresponding upstream permission plus
`upstreams.connection.update`. Reading a definition
requires upstream read and connection update permissions. Updates also require
read access. All three operations require read and catalog access on each
referenced provider. Package selection follows the draft owner's scope.

Each selected tool must bind all its dependencies exactly once, including
conditional branches. The composite upstream owner determines eligible providers.
A team can bind enabled REST sources owned by that team. A tenant-wide composite
can bind enabled REST sources anywhere in the same tenant. Binding a team source
from tenant scope requires tenant-wide `upstreams.connection.update` on the editor.
An unmanaged workspace role alone cannot confer that authority. No separate
provider approval is required. A tenant-visible plugin used by a team inherits
the team's narrower reach. Existing virtual server publication rules still apply.

Use original operation names. The operation must be an enabled GET,
marked read-only on the REST operation. Invocation security inherits this setting.
An effective false override excludes the operation. Targets must have no identity,
step-up or approval requirement. Saving performs no outbound requests.

The stored target ID, ownership epoch, revisions and contract digests support
snapshot publication checks. Hidden parameter values and internal digests are
never returned. The saved definition remains a historical selection if the
package is disabled or the target changes. The response sets `needsReview` if
package eligibility, ownership epoch, provider configuration or invocation
policy no longer matches. This advisory flag can change while the definition
ETag stays the same. `issues` identifies affected tool dependencies.
`selections` reports aliases and configuration decisions on readable servers,
including orphaned selections. These fields may be absent when empty.
Recheck and replace the definition to pin updated targets.
Publication must independently verify the exact contracts. Uploading a newer
package never retargets an existing draft.

Enabling requests publication. Each snapshot checks server policy, owner approval,
package scope, limits and every pinned edge. Provider versions apply to the whole
upstream, so a revision change requires reviewing all tools bound to that provider.
Replacing a definition preserves activation. Changing a package or pinned edge
revokes pending and approved grants for affected tools.

Each gateway prepares the exact publication in its [embedded runtime](composite-embedded.md). Valid selections stay pending until local preparation succeeds.
The management catalog can show selectable tools while MCP discovery omits them.

The REST provider quota panel lists visible dependent tools and operations.
The response-only `uses` field can change independently of the quota revision.

## REST target quotas

A REST upstream has one budget per tenant and upstream ID across all its
operations, virtual servers and callers. A direct invocation and a composite
step each consume one admission at the target. A composite tool that calls
the same target three times needs three admissions. Existing caller and
virtual server limits still apply. There is no priority or waiting queue.

Edit **REST target quota** on a saved REST upstream. Both limits default to
zero, which disables that limit independently.

- `GET /upstreams/{slug}/rest-quota` requires upstream read access.
  Keep the returned `upstreamId` and the quota's own ETag.
- `PUT /upstreams/{slug}/rest-quota` also requires `upstreams.connection.update`.
  Send that ETag in `If-Match` and supply `upstreamId`, `concurrent` and
  `perMinute`. A stale revision or replaced provider returns 412.
- `concurrent` (0–4096) limits active operations on each gateway pod.
  Saturation returns 429 before spending a rate token. Adding replicas
  increases aggregate concurrency.
- `perMinute` (0–1000000) controls a continuously refilled token bucket
  with the same burst capacity. Redis shares it across pods when configured.
  Otherwise each pod has its own bucket. Exhaustion returns 429 with
  `Retry-After`. A shared limiter failure returns 503. An admitted operation
  consumes its token even if execution subsequently fails.

Each pod applies changes on snapshot refresh. Existing counter keys remain
stable. No tool rebinding, pool restart or per-call SQL lookup is required.
During propagation pods may briefly enforce different settings.

## Endpoint overview

| Area | Endpoints |
|---|---|
| Info | `GET /info`, `GET /me` |
| Upstreams | CRUD on `/upstreams` (with optional `auth` block for OAuth client credentials), `GET /upstreams/{slug}/tools`, `POST /upstreams/{slug}/refresh-tools`, `POST /connection-tests` |
| Virtual servers | CRUD on `/virtual-servers` |
| Identity bindings | CRUD on `/identity-bindings`, dry-run `POST /identity-bindings/evaluate` |
| Agent keys | CRUD on `/agent-keys`, `POST .../rotate`, `POST .../revoke` |
| Token assignments | Administrator-only GET and PATCH on `/admin-tokens/{slug}/assignments` |
| Admin tokens | CRUD on `/admin-tokens`, `POST .../rotate`, `POST .../revoke` |
| Revocations | `POST /revocations/jwts`, `POST /revocations/sessions` |
| Audit | `GET /audit-events`, `GET /audit-status` |
| Declarative | `GET /export`, `POST /apply` |

## Export and apply (GitOps)

Treat the export as configuration, not a complete backup. Protect it as
sensitive material even when credential fields are omitted. Keep a separate
database backup, keyring and copies of plugin artifacts.

1. Read `GET /api/v1/export`. Review the resources and permissions needed in
   the destination. Supply omitted provider credentials through protected channels.
2. Provision providers first. Upload the required plugin versions and recreate
   composite bindings before applying virtual servers that reference them.
   Composite upstreams are excluded from declarative export and prune.
3. Preview `POST /api/v1/apply?dryRun=true`. Review deletions and the base
   revision. Resolve conflicts against a new preview. Apply the approved
   document through `POST /api/v1/apply`, then verify discovery as a real caller.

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

## Scoped control-plane tokens

Platform administrators can include `assignments` and `roleVersions` together
when creating a token with explicit `scope: "read"`. Omit both for the
original unassigned flow. Use the IDs and versions from `GET /api/v1/roles`
and resource IDs from `GET /api/v1/access/scopes?kind=upstream`. Creation
commits all assignments and the token together. The secret appears once.

```json
{
  "slug": "crm-deploy",
  "scope": "read",
  "roleVersions": {"11111111-1111-4111-8111-111111111111": 1},
  "assignments": [{
    "roleIds": ["11111111-1111-4111-8111-111111111111"],
    "scope": {"kind": "upstream", "id": "22222222-2222-4222-8222-222222222222"},
    "enabled": true
  }]
}
```

GET the assignments endpoint and send its quoted ETag as `If-Match` on
PATCH. Supply `add` with new assignments, `update` with complete assignments
including ID and version, or `remove` with ID and version pairs. Include
`roleVersions` for all roles in added or updated rows. Omitted rows remain
unchanged. The server supplies the principal. Choose explicit capture scopes
for payload roles. Only active restricted tokens can be edited here.
On 412 reload roles and assignments before reviewing and retrying.

## Change requests

Set `VMCP_CHANGE_MANAGEMENT_ENABLED=true` on every control-plane replica to require approval for upstream and virtual server writes. Deploy the migration and the same flag on all replicas before accepting management traffic. The default is false. Changing the flag leaves existing requests, reservations and scheduled jobs intact. Check `GET /me` for `changeManagement` and `manageChanges`.

With approval enabled, send the usual JSON and conditional headers to the existing write endpoint. This covers create, replace, patch, delete, composite definitions, REST quota and upstream invocation security. Submit separately versioned sections individually. For a preview, send `X-VMCP-Change-Preview: true` without the scheduling headers. The preview returns the masked difference without reserving the resource.

For submission include both headers below.

- `X-VMCP-Change-Reason` carries the standard Base64 encoding of a nonblank UTF-8 reason, up to 4096 decoded bytes. Do not include secrets.
- `X-VMCP-Apply-At` is an RFC 3339 date and time with an explicit offset, for example `2027-02-12T20:00:00+03:00`.

A 202 response returns the request ID and a Location header. Live data stays unchanged. An open request blocks another submission or direct save with 409 until cancelled, rejected, applied or failed. Remove dependent selections before submitting an upstream deletion. Protected bulk apply and prune operations are rejected when approval is enabled. Dry runs remain available. Discovery, connection testing and tool access grants have independent lifecycles.

Use `GET /change-requests?status=pending_approval` to find requests within the caller's management scope. Use `kind=virtual_server&slug=example` or `kind=upstream&slug=example` for readable resource history. Lists return up to 50 items and a `more` flag. Advance `offset` by 50. Status accepts `open`, `history` or an individual state. Read `GET /change-requests/{id}` for masked differences, actions and events. `GET /upstreams/{slug}/impact` returns visible virtual servers with direct or composite dependencies in either mode.

A reviewer can send the following JSON to `POST /change-requests/{id}/decision`.

```json
{"action":"approve","comment":"Maintenance window confirmed","externalReference":"CHG-1042"}
```

Other actions are `reject` and `cancel`. The external reference is optional. A late approval returns 409 with code `apply_time_passed`. Confirm that immediate execution is intended before retrying with `confirmImmediate: true`. A successful decision acknowledges the decision only. Check the request for the application outcome.

Each replica scans scheduled work every 30 seconds using database time. The scheduler rechecks the resource, permissions and dependencies, then commits the configuration and outcome together. Late approval also triggers an immediate attempt. Separate replicas can select the same ID, but only one can commit it. A failed request releases the reservation. Submit a corrected request after reviewing its events.

Keep the encryption keys needed to read pending payloads. A terminal transition clears the encrypted payload. Request metadata, masked differences and events remain in the history.
