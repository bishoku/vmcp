# Upstreams

[MCP](#mcp-connection) · [REST](#rest-api-upstreams) · [Schema editor](#rest-operation-and-schema-workspaces) · [Header mappings](#per-call-request-header-mappings) · [Deletion](#deleting)

Choose the source by what one published tool needs to do.

| Type | Use it for | Configuration |
|---|---|---|
| MCP | Existing tools, resources or prompts | Connect an HTTP server and refresh discovery below |
| REST API | One HTTP operation per tool | [First operation](REST-Operations.md) or [detailed reference](#rest-api-upstreams) |
| Composite REST | Several calls, conditional logic or a combined result | [Upload and bind a plugin](Composite-REST.md) |

Saving a source does not expose it to agents. Select its capabilities on a
[virtual server](Virtual-Servers.md). Keep ownership and [approval](Teams-and-Projects.md)
separate from the credentials used to contact the provider.

## MCP connection

| Field | Meaning |
|---|---|
| `slug` | Identifier in URLs and tool names (`[a-z0-9-]`) |
| `name`, `description` | Display text |
| `url` | Endpoint, `http://` or `https://` |
| `fallbackUrls` | Up to 5 more URLs of the same server, tried in order ([failover](Resilience-and-HA.md)) |
| `transport` | `streamable_http` (default) or `sse` (legacy HTTP+SSE) |
| `enabled` | Disabled upstreams are not served |
| `headers` | Sent on every upstream request, typically `Authorization`. **Encrypted at rest, write-only, never returned**; the API only lists `headerNames` |
| `tls` | Custom CA, server name override, mTLS ([Upstream TLS](Upstream-TLS.md)) |

## View and edit in the web UI

On the **Tools** tab of an MCP upstream, open a discovered tool by name.
**Overview** shows its full description and upstream hints. Expand fields under
**Input schema** or **Output schema**, or open **Schema JSON** to copy the
stored schema. Missing output schemas mean the provider did not declare the
shape of the result. **Previous** and **Next** follow the filtered tool list.
Inspecting a tool uses the stored discovery snapshot without contacting the provider.


The Upstreams table opens a dedicated page at `/upstreams/<slug>`. Saved
configuration opens read-only, with node health and stored discovery snapshots.
Choose **Edit upstream** at the top to change connection settings, credentials,
TLS or OAuth. **Save** writes the versioned configuration and returns to read-only
mode; **Cancel** restores saved values after confirming any unsaved changes.
Viewers cannot enter edit mode. **Add upstream** opens a full-page creation form.

**Test stored credentials** uses the saved configuration. In edit mode,
**Test edited connection** uses the draft and only credentials entered in this
session; stored secret values remain write-only. Reloading discovery snapshots
reads the cache. Use **Refresh capabilities** in the upstream table for fresh
discovery. Existing `?inspect=<slug>` links redirect to the dedicated detail page.

## Discovering tools and catalogs

`POST /api/v1/upstreams/{slug}/refresh-tools` connects, lists the tools and caches them. The response reports
`added`, `removed`, `changed` and **orphaned selections** (virtual-server entries whose upstream tool vanished).
`POST /api/v1/connection-tests` tries a connection without saving anything (the UI's "Test connection").

Cached schemas help discovery during an outage. Live calls still require an available provider. Refresh when an upstream
changes its tools, resources or prompts. Discovery also caches advertised resources,
URI templates, prompts and capability metadata. See [catalogs](MCP_CATALOGS.md).
A saved upstream can be tested with `POST /api/v1/upstreams/{slug}/connection-test`
without returning its credentials.

## Editing headers safely

`PUT` with `headers` omitted keeps the stored headers; `{}` clears them. With `PATCH`, a header set to `null` is deleted
and others are merged. Exported configuration never contains header values.

## Deleting

Deleting an upstream used by virtual servers returns `409` unless you pass `?force=true`, which also removes those
selections.

## REST API upstreams

Choose **REST API** when creating an upstream to publish existing JSON HTTP services
as MCP tools. Existing upstreams remain MCP servers; `kind` cannot change after creation.
REST operations participate in the same virtual-server selection, aliases, description
overrides, tool policies, approvals, rate limits, PII handling and configured audit mode.
Local virtual-server guidance can refer to them like other tools.

Open the saved upstream and edit its operations. Each opens a separate
[operation and schema workspace](#rest-operation-and-schema-workspaces).
Apply changes to the draft and save the upstream. Use [preview and explicit testing](#preview-explicit-testing-and-api-automation)
to check the generated contract and request before publication.

Each enabled operation defines a tool name, description (up to 20,000 characters),
method, path and schemas. Entering `/orders/{id}` automatically creates a required path
parameter. Visual parameter rows edit names, scalar types, descriptions and required
flags; **Add query parameter** adds filters or options. Existing imported schema
constraints are preserved. **Advanced · body, response & headers** exposes parameter
JSON editing, inline JSON schemas, response field selection, success statuses and
write-only operation headers.
Invalid JSON must be corrected or explicitly discarded before switching operations.

**Connection & authentication** contains the base URL, identifier, service credentials
and request controls. **Advanced connection settings** contains TLS and shared headers.
Edits update the upstream draft; only the main **Save** updates the saved catalog.
Saving never calls the REST service. The tool catalog and configuration are updated
in one transaction. Select tools separately in a virtual server to expose them to agents.
Disabling/removing an operation makes existing selections orphaned and unavailable
after configuration propagation.

The live MCP preview contains input/output schemas (including the `result` wrapper)
and tool annotations, but no authentication or request-header values. It is a local
draft preview, not a service test or a substitute for save-time backend validation.
Real request previews and execution tests still use the saved configuration.

### Diagnosing REST connection failures

Data-plane `upstream call failed` logs include a safe `reason`, `detail`, execution
`stage`, `duration_ms`, `virtual_server`, `request_id` and `trace_id`. For example,
`egress_host_not_allowed` means the destination must be included in
`VMCP_EGRESS_ALLOW_HOSTS`. When that variable is nonempty, public hosts also require
an explicit entry. Private/loopback addresses additionally require an allowed CIDR.
Retain existing host entries when adding a service, and recreate containers after
changing their environment; restarting an existing container does not update it.

Other reasons distinguish DNS failure, timeout, certificate verification failure,
connection refusal/reset and prohibited destinations. Diagnostics never log the
raw transport error, request URL/query, headers, arguments or response body.
Agent-facing transport errors remain generic. A successful HTTP status on the
MCP POST does not imply a successful tool call; inspect its JSON-RPC result/error.

### Requests and responses

- Methods: GET, POST, PUT, PATCH and DELETE. Paths append to the base URL, e.g.
  `https://internal.example/api` + `/orders/{id}`. No dynamic hosts, traversal,
  redirects or fallback URLs are supported.
- Named path/query parameters have scalar JSON schemas (`string`, `integer`, `number`,
  `boolean`). Path parameters are always required. Values are validated and URL encoded.
- An object request-body schema contributes its top-level properties to the tool arguments.
  An array uses one named argument for the entire HTTP body. GET bodies are unsupported.
- Responses are limited to 1 MiB. By default they use JSON (204 maps to `null`) and must match any configured
  response schema. Operations can also return [plain text](#plain-text-rest-responses). Optional response-field selection keeps declared object fields, including nested fields and array item properties.
  MCP output is an object `{ "result": ... }`, returned as structured content and JSON text.
- Schemas are inline JSON Schema 2020-12; schema references, multipart uploads, binary
  responses, streaming and pagination orchestration are outside this version.
  OpenAPI/Swagger import can expand compatible local references before saving (see below).
- Success defaults to any 2xx response; an optional allowlist narrows it. Error responses
  expose status and a sanitized message, never raw backend bodies or credentials.
- The total request timeout (including token acquisition) is 1–120 seconds, default 30.
  vMCP does not replay failed REST operations, including lost responses on pooled
  HTTP/1.1 or HTTP/2 connections and 401 responses. Operator-supplied idempotency
  headers do not enable transport replay. A timeout does
  not prove that a write failed; verify the service state before a user-initiated retry.

### Authentication, headers and identity

`rest.auth.type` supports `none`, `basic`, `bearer` and `oauth2`. OAuth uses the client
credentials grant, optional scopes/audience, and explicit `client_secret_basic` or
`client_secret_post` token authentication. Tokens are cached and shared per credential
configuration on each node. Token endpoints use system TLS trust; upstream custom CA
and mTLS settings apply to the REST service itself. Agent credentials are never reused
as service credentials.

REST configuration, authentication secrets and operation header values are encrypted at
rest. API reads and exports include secret-presence flags and header names only. Omitted
or empty auth secrets retain existing values when the auth type stays the same; changing
the type to `none` clears managed authentication. A supplied `rest` block replaces its
settings/operation list; omitting the whole block preserves it. Operation headers are
preserved by operation name when omitted, replaced when supplied, and cleared by `{}`.
Common upstream headers retain the existing PUT/PATCH semantics described above.

Common and operation-level manual headers support API keys and other service metadata.
Operation headers override common headers case-insensitively. Managed authentication
cannot be combined with a manual `Authorization` header. Transport-controlled headers
and all `X-VMCP-*` headers are reserved. Never put secrets in tool descriptions, schemas,
paths or query parameters: those are not secret fields and can be visible to agents/operators.

Enable `forwardIdentity` to send `X-VMCP-Agent-Id`, `X-VMCP-Auth-Type` and
`X-VMCP-Virtual-Server` from the authenticated vMCP session. Agent-key callers use the
immutable key record ID; OAuth callers use a stable SHA-256 digest scoped by tenant,
issuer and subject. Caller-supplied headers, tool arguments and MCP clientInfo cannot
choose these values. Anonymous calls omit identity headers; `requireIdentity` rejects
them before dispatch. These headers are trusted gateway metadata, not delegated user
authorization: the REST service must authenticate vMCP and restrict direct access before
relying on them.

HTTPS is required for both service and token endpoint. `allowInsecureHttp` is an explicit
exception for trusted development networks. Existing egress allowlists, DNS/IP checks,
proxy restrictions and TLS verification still apply, including for OAuth token requests.

### Preview, explicit testing and API automation

`POST /api/v1/upstreams/{slug}/rest/preview` validates arguments and returns the prepared
request with masked header values. It performs no network request. Both endpoints require `upstreams.rest.execute`.
`POST /api/v1/upstreams/{slug}/rest/test` executes a real operation with saved credentials;
it also requires an enabled upstream and matching `If-Match`. The UI asks for
confirmation because the operation may change service data. Administrative tests do not
impersonate an agent; identity-required operations must be tested through an authenticated
MCP client. Both endpoints accept `{ "operation": "lookup", "arguments": { "id": "42" } }`.

**Refresh Tools** regenerates the REST catalog from the saved operations and updates
existing virtual tool selections. It requires catalog refresh permission and performs
no network request. REST endpoints are never automatically contacted by discovery or health probes. The recorded health indicator
therefore does not imply REST availability. Runtime calls use the common circuit breaker,
metrics and audit pipeline.

Create/update REST upstreams through the existing upstream CRUD and export/apply APIs.
The canonical OpenAPI document describes all REST fields and endpoints. For example:

```json
{
  "slug": "orders",
  "name": "Orders API",
  "kind": "rest",
  "url": "https://orders.internal/api",
  "rest": {
    "auth": { "type": "basic", "username": "vmcp", "password": "PROVISION_SECRET_HERE" },
    "timeoutSeconds": 30,
    "forwardIdentity": true,
    "requireIdentity": true,
    "operations": [{
      "name": "get_order",
      "description": "Retrieve one order by its identifier.",
      "enabled": true,
      "method": "GET",
      "path": "/orders/{id}",
      "readOnly": true,
      "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string" } }],
      "responseSchema": { "type": "object" }
    }]
  }
}
```

Secret rotation includes encrypted REST configuration.
Snapshot refreshes reuse immutable prepared REST schemas when the decrypted
configuration, base URL and common headers are unchanged. Changed definitions are
revalidated; snapshot freshness, authenticated decryption and authorization checks
remain enforced.

### Import OpenAPI / Swagger definitions

In a REST upstream draft, choose **Import OpenAPI / Swagger** and upload a local
JSON/YAML file or paste its contents. **Analyze definition** lists the operations;
nothing is selected, saved or executed automatically. Search by method, path, tag
or tool name, select the operations to include, and choose **Add to draft**. Use **Preview** on an operation to inspect its MCP definition. Review
or edit the imported operations, then use the upstream's main **Save** action.
Canceling the import or upstream draft does not change saved configuration.

The import preview is available to authenticated control plane users through
`POST /api/v1/rest-imports` with `{ "document": "<complete JSON or YAML text>" }`.
The response contains `title`, `version`, informational `servers`, `warnings` and
`operations`. Each candidate has a stable method/path `id`, `summary`, `tags`,
`warnings`, `errors` and, when compatible, an `operation` in the regular REST format.
Choose candidates explicitly and submit them with the existing upstream CRUD API.
The preview creates no upstreams and does not change the configuration revision.

Supported source formats are Swagger 2.0 and OpenAPI 3.0/3.1. Local `#/...`
references are expanded, inherited path parameters are merged with operation
parameters, and operation IDs become normalized tool names. Duplicate names receive
suffixes. In the UI, collisions with current tool names also receive new names;
existing operations are never replaced. An already configured method/path cannot be
added again through the importer. The 200-operation upstream limit still applies.

The importer preserves authentication, manual headers, TLS, HTTP exceptions and
agent identity settings. Declared servers are shown for manual comparison with the
configured base URL. Declared security requirements produce a review warning;
token endpoints, credentials and security schemes are never applied automatically.
GET operations remain conservatively marked `readOnly: false` until reviewed.
Examples and defaults are omitted from generated schemas. Read-only request
properties and their required entries are removed; write-only response fields
require manual filtering and are reported as incompatible.

Incomplete operations show the conversion error. When the importer has a partial definition, choose **Repair operation**, review the converted fields, complete any missing mappings, then accept the reviewed definition and select it. Repair drafts start disabled and exist only in the current editor session. Unsupported operations without a partial definition remain unavailable. This
includes external/cyclic references, operation/path-specific servers, multipart or
binary bodies, dynamic header/cookie/form parameters, unsupported serialization,
and success responses without JSON content (except 204). JSON bodies use
`application/json`. Only explicit 2xx statuses are imported; `default` and range
responses alone require manual configuration. Multiple success schemas become an
`anyOf`. Optional request bodies receive an explicit warning because this REST
adapter sends a JSON body on every call. OpenAPI 3.0 nullable types and boolean
exclusive bounds are converted to inline JSON Schema. Schema identifiers and
implicit discriminator subtypes require manual review.

In OpenAPI 3.1 parameter, request and response **schemas**, a local `$ref`
can appear alongside the following fields, including in nested schemas.

| Fields beside `$ref` | Import behavior |
| --- | --- |
| `description`, `title`, `summary` (strings), `deprecated` (boolean) | The value nearest the use site wins for each field. The shared component stays unchanged. |
| `default`, `example`, `examples`, `xml`, `externalDocs` | Removed as for inline schemas. vMCP leaves defaults to the upstream. |
| Validation rules such as `minLength`, `pattern` or `required`, plus `readOnly`, `writeOnly` and other siblings | Review manually. These combinations can be valid OpenAPI 3.1 but the importer does not combine their rules. |

For example, a property with `{"$ref":"#/components/schemas/State","default":"OPEN"}`
keeps the referenced enum. If the property is optional and omitted, vMCP sends
no value for it. For Swagger 2.0, OpenAPI 3.0 and references outside schemas
(including Path Items), only `description` and `summary` are accepted beside
`$ref`. All references must resolve to objects within the same document.

For response `oneOf` and `anyOf`, OpenAPI `discriminator.propertyName` is
displayed as a hint. Mappings must target explicitly listed local alternatives.
The importer expands references, uses component names as fallback titles and
keeps the discriminator property name. Mapping targets are not used for routing.
Define distinguishing constraints (for example, a required tag with a distinct
single-value enum per branch). A discriminator alone cannot make overlapping
`oneOf` branches valid. Request discriminators still require manual review.

The source limit is 5 MiB, with at most 1,000 source operations and an 8 MiB preview.
REST configurations can contain up to 12 MiB. When using an external ingress or gateway, allow the JSON-wrapped import request through to the web proxy (32 MiB transport budget). Nesting and reference expansion are bounded. Multiple YAML documents, aliases,
custom tags and duplicate keys are rejected. The importer never fetches a URL or
reads referenced files. Existing REST save-time validation and all runtime security
controls still apply to imported operations.

For repeatable transfers between environments, **Export operations** writes a versioned JSON file containing tool names, descriptions, parameters, schemas, response projections and catalog settings. On the destination REST upstream choose **Import operations file**, review the changed fields, select additions and updates individually, then apply to the draft and save. Both groups start unselected. **Select new** includes only matching additions. Check the hidden selection count when filtering. Review any warning about removing response filters before accepting an update. Matching uses the tool name. Destination-only tools and operation headers are retained. Connection URL, auth, TLS and upstream settings stay local. A rename creates a new tool. Review literal defaults and schemas for environment-specific values before sharing the file.

Format references: [OpenAPI 3.0](https://spec.openapis.org/oas/v3.0.4.html),
[OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0.html),
[Swagger 2.0](https://spec.openapis.org/oas/v2.0.html).

### Build REST schemas visually

The REST workspace includes visual request-body and response schema editors.
Paste example JSON and choose **Generate request body schema** or **Generate
response schema**, then edit types, descriptions and required fields. Objects
expand into nested fields; arrays expose their item schema. GET operations do
not show a request-body editor. Generating, checking or applying a schema validates the inline schema and its example (when present) on the control plane. Apply operation checks the parameter defaults and operation schemas in one request. Validation takes no upstream credentials, makes no upstream call and excludes examples from audit payload capture. Applied changes stay in the editor draft until **Save**.

Inferred fields start optional. Null values, empty arrays and mixed-type arrays
need an explicit type choice. Examples supplement existing definitions without
replacing imported constraints, required fields or scalar types. Closed objects
(`additionalProperties: false`) do not gain fields from examples. Complex schema
sections remain available through the advanced JSON editor; constrained types
are locked in the visual editor to avoid silently dropping imported rules.

Open **Details → Preview & test** for a saved, enabled operation. Complete the required
fields and expand optional groups as needed. Use **Reset** on a field to omit it.
Omitting a value is different from sending false, zero, an empty string or null.
Use the inline JSON editor for complex fields or switch the whole request to
**JSON** to paste tool arguments. Review the URL, masked headers and body with
**Preview request**. The web console requires a fresh successful preview and
confirmation for each execution. Changing an argument invalidates the preview.
Direct API clients retain the same request and version requirements.

For a saved upstream, **Execute test request** uses the saved configuration and
credentials, even while editing a draft. After a successful test, **Use test
response as schema** adds schema information to the matching draft operation.
It uses the returned result, including any saved response-field projection, not
the MCP envelope. Failed results cannot be used. Save the draft to publish the
schema. New operations must first be saved before they can be tested; execution
requires `upstreams.rest.execute` and explicit confirmation in the web console.

### Diagnose REST request-body mapping

For an object body, each top-level JSON property is a tool argument alongside the
path and query parameters. For example, an agent can call an order update with:

```json
{"name":"orders__update","arguments":{"id":"ORD-42","notify":false,"order":{"items":[{"productId":"SKU-1","quantity":2}]}}}
```

With `id` in the path and `notify` in the query, vMCP sends
`PUT /orders/ORD-42?notify=false` and the following JSON body:

```json
{"order":{"items":[{"productId":"SKU-1","quantity":2}]}}
```

Only the top level is flattened. Nested objects, arrays, nulls, numeric
precision and field names are preserved. Additional fields follow the body
schema. A property literally named `body` is an ordinary field. When all body
properties are optional, omitting them sends `{}`. Path and query names,
including fixed parameters, must be distinct from body fields.

For a root array, set **Array argument name** under **Request body**
(default `body`). For example, naming it `items` maps `{"items":[1,2]}` to HTTP
body `[1,2]`. Scalar bodies use the required argument `body`. Declare the root
type explicitly. Scalar unions are supported. When an object body has path or
query parameters, put complex constraints on its properties. Whole-object
constraints that cannot be applied to the combined tool arguments are rejected
when configuring the operation.

Virtual-server **PII argument masking** is a separate step before REST validation
and dispatch: when enabled, it intentionally replaces matching argument values.
This can make customer/product identifiers invalid for the service. Saved-upstream
preview does not apply a virtual server's PII policy. Audit payload masking only
changes recorded evidence and does not change the request sent upstream.

| Observation | Interpretation |
| --- | --- |
| `arguments do not match the operation input schema` | Rejected before HTTP dispatch. Check exact field names, types, and nested `required` constraints against `tools/list`. The current message does not identify the failing field. |
| `REST service returned HTTP 400/422` | The request reached the service, which rejected it. Example-inferred fields are optional until marked required; missing business fields can pass the gateway's schema. |
| `REST service returned HTTP 201` | The endpoint responded with 201, but the configured success-status list excluded it. An empty list accepts all 2xx responses. The operation may already have succeeded. |
| `REST response does not match the configured schema` | The request was sent; response validation failed. Configure the schema for the raw service response, not the MCP result envelope. A 204 response is validated as null. |
| `REST service returned invalid JSON` | The request was sent, but a non-204 response was not valid JSON, including an empty 201 response. The operation may already have succeeded. |

Use **Preview request** on the saved upstream with the same MCP arguments to
inspect the URL and body without executing the operation. Save draft schema
changes first, and refresh the client's `tools/list` after configuration updates.
With upstream audit capture enabled, inspect the request and response records
to compare the constructed body and HTTP status; captured data is masked and
bounded, not a byte-for-byte substitute for the service's own request trace.
Do not blindly retry a create operation after a response-validation failure:
verify whether the service created the order first.

### Optional mock upstreams with shared WireMock

To serve synthetic HTTP responses through normal REST operations, follow the
[WireMock setup and rule guide](Mock-Upstreams.md). To exercise compiled WASM
without starting an HTTP service, use [CLI mocks](Composite-REST.md).

### Fixed parameters and fallback values

Keep the operation path as a path, for example `/sample`. Define query parameters
in the operation modal's **Parameters** section rather than appending
`?type=1&content={content}` to the path.

Each path or query parameter supports:

- **Expose to MCP** (enabled by default): include the parameter in the tool's
  input schema. Disable it to send a fixed value that callers cannot override.
- **Use default value**: apply a configured value only when an exposed argument
  is absent. An explicit `0`, `false`, or empty string overrides the fallback.
  Hidden parameters must have a fixed value, so this option cannot be disabled
  while the parameter is hidden.
- **Required**: require a caller argument when no default exists. A configured
  default satisfies the requirement, including for path parameters; the argument
  is then optional in the MCP input schema. Removing the default restores the
  existing required setting. Path arguments without defaults remain required.

For `/sample?type=1&content={content}`, use path `/sample` and parameters:

```json
[
  {
    "name": "type", "in": "query", "required": false,
    "exposeToMcp": false, "defaultValue": 1,
    "schema": {"type": "integer", "enum": [1, 2]}
  },
  {
    "name": "content", "in": "query", "required": false,
    "exposeToMcp": true, "defaultValue": "all",
    "schema": {"type": "string"}
  }
]
```

Only `content` appears in the MCP input schema. Calling with `{}` sends
`type=1&content=all`. Calling with `{"content":"a&b"}` sends `type=1` and
URL-encoded `content=a%26b`. Supplying `type` as a tool argument is rejected before
an upstream request is sent. An exposed optional parameter without a default is
omitted from the URL when absent.

Configured values are validated against the parameter's complete schema,
including enums, patterns, and numeric bounds. Null, arrays, and objects are not
supported for these scalar parameters. An explicitly invalid caller argument
fails validation rather than falling back. Request preview and actual calls use
the same resolver and URL encoding. These settings apply to path/query
parameters, not request-body properties.

`schema.default` alone remains an annotation and does not activate runtime
fallback. This preserves existing definitions and imported OpenAPI behavior.
Enable **Use default value** to activate a fallback; an imported schema default
is offered as the initial value. Omitted `exposeToMcp` preserves the existing
behavior of exposing the parameter. Refresh clients’
`tools/list` after saving.

### Select the fields returned to agents

Use **Fields returned to the agent** in the response schema modal's **Returned fields**
view. **Full response** keeps the original response, including undeclared fields.
**Selected fields only** starts with declared root properties. Expand a branch to
select individual children, including properties inside arrays. Search by field
name or nested path. Selecting a parent includes its entire contents; unchecking
a child narrows that branch to its remaining declared fields. Keep at least one
selection, or explicitly choose **Full response**.

For example, selecting `order.id`, `order.items[].productId` and
`order.items[].quantity` removes other fields while preserving the `order` object,
array order and number of items. Root arrays and nested arrays work the same way.
Optional missing fields remain absent; null values and empty arrays are preserved.


OpenAPI imports, portable operations and manually entered JSON use the same
selection rules. Existing definitions work without reimporting. Compatible
`allOf` branches contribute named properties and required flags, including inside
arrays. At least one branch must establish the container type. A bare
`properties` map does not guarantee an object. Review **Schema JSON** before
adding a type, as this changes which upstream responses pass validation.

**One selection across variants.** For `oneOf` and `anyOf`, use the variant
list to filter the visible fields. Changing the view keeps your selections.
A shared path applies wherever declared, including each matching array item.
Selecting a whole object still includes everything inside it. A branch with
no selected properties returns an empty object. Include a common ID or tag
when the agent needs to identify the result.

For example, select `name` from Individual and `companyName` from Company.
An Individual returns only `name`, even if the payload includes an undeclared
`companyName`. The original schema must match exactly one branch for `oneOf`.
For overlapping `anyOf`, **the first matching branch in schema order wins**.
Place more specific variants first. OpenAPI success responses are combined
in status order and matched by schema, independently of the HTTP status.
Filtering can remove distinguishing fields, so the advertised output uses
`anyOf` for distinct projected shapes and collapses identical outputs.

Object and array alternatives can coexist. Plain null responses (including
HTTP 204) remain null. Mixed scalar branches, conditional schemas and dynamic
keys can limit traversal. Projection expands at most 128 variant branches.
When a branch cannot be expanded, select its parent only if returning everything
inside that parent is appropriate. The original schema remains intact. Selection
does not repair contradictory source constraints.

Use **Select declared leaves** to narrow expanded objects to named fields.
Branches without selectable children pass through whole, including future keys.
**Clear selection** leaves an incomplete draft until you select a path or choose
**Full response**. Paste an example in the example tab to preview filtered JSON
locally for simple selections. For variant selections, **Check and preview
variants** sends the example to the control plane for schema matching, with a
limit of 128 branch checks. Use synthetic data. No upstream call is made.
Check the schema and example before saving.

Review field availability during OpenAPI import. Portable v1 files retain the
original schema and selection paths. Review before and incoming definitions
when updating an existing operation, especially if filtering is removed.
Fix invalid paths in the source before applying the import.

The MCP preview and advertised output schema reflect the selection, including
required flags. The same projection applies to structured and text tool output.
The original schema validates the upstream response before projection. Narrowed
branches omit unselected and undeclared fields. Resolve selection errors when
changing the schema before saving.

The API stores nested selections as literal property-name segments, with arrays
traversed implicitly:

```json
{
  "responseFieldPaths": [
    ["order", "id"],
    ["order", "items", "productId"],
    ["order", "items", "quantity"]
  ]
}
```

Paths support up to 256 selections, 32 property names per path and 1024 UTF-8
bytes per property name. Duplicate or overlapping parent/child paths are rejected.
Dots, slashes and asterisks in names are literal. Existing `responseFields` remains
supported for literal top-level properties; do not set both options. Empty or
omitted selections return the full response. Verify the projected
response. Refresh clients' `tools/list` after saving.

### Per-call caller context

Upstream **Caller context** settings optionally forward selected string fields from
`tools/call` → `params._meta`. This is caller-supplied application context, not a
verified vMCP identity. The agent backend supplies a current token on every call;
the upstream validates it and enforces its own authorization. vMCP does not exchange,
refresh, or validate these tokens. vMCP authentication remains separate.

Example upstream configuration (REST):

```json
{
  "callerContext": {
    "enabled": true,
    "namespaces": [
      {
        "metaKey": "com.bank/caller-context",
        "fields": [{"name": "token", "header": "X-Bank-User-Token", "required": true}]
      },
      {
        "metaKey": "com.bank/chat",
        "fields": [{"name": "chatSessionId", "header": "X-Chat-Session-Id"}]
      }
    ]
  }
}
```

The agent sends:

```json
{
  "name": "getProducts",
  "arguments": {},
  "_meta": {
    "com.bank/caller-context": {
      "token": "example-upstream-token"
    },
    "com.bank/chat": {
      "chatSessionId": "chat-456"
    }
  }
}
```

For MCP upstreams, omit `header` and `bearer` from the field definitions. Selected
fields keep their namespace in outgoing tool metadata; unrelated fields are not
forwarded. Gateway-managed progress correlation is preserved. Both Streamable HTTP
and legacy SSE are supported. Context is not added to discovery or initialization.

For REST, a field may target `Authorization` with `"bearer": true` to prepend
`Bearer `. Managed REST authentication must then be `none`, and neither common nor
operation-level static headers may configure the same header. Header matching is
case-insensitive. Transport-managed and `X-VMCP-*` headers cannot be targets.
REST redirects are not followed. All configured MCP fallback URLs belong to the
same trusted upstream and may receive the selected metadata after a fallback.

The feature is disabled by default. Rules apply to every tool call to the selected
upstream. Missing optional or empty optional values are omitted; missing/empty
required fields and invalid supplied values reject the call before dispatch.
Fields must be strings, at most 8 KiB (including an optional Bearer prefix), without
CR, LF or NUL; total incoming metadata is limited to 32 KiB when enabled. At most 16
fields may be configured across all groups. Each namespace must be unique.
Field names can repeat across groups. REST header targets must be unique across
all groups. The global switch retains the configured groups when turned off.
For REST only, the reserved namespace `vmcp/internal` reads
[virtual server values](Virtual-Servers.md#upstream-metadata) for the current target.
Clients cannot override or supply those fields. They are excluded from identity
verification. Other namespaces continue to read caller metadata. Outbound
headers are request-scoped and never cached on a session or
shared HTTP client. Chat session IDs are distinct from MCP session IDs.

API create, PUT, PATCH, and declarative apply/export support `callerContext`.
Older single-group inputs with `metaKey` and `fields` are still accepted.
Responses and exports use `namespaces`. Do not mix the two forms.
Omission preserves saved settings; `{}` clears them. The entire supplied block
replaces previous rules. The editor stores mapping rules, never runtime tokens.
REST preview shows mapping placeholders. REST execution tests cannot supply caller
context; test required fields using an actual MCP tool call instead.

Caller context defaults off. Audit and log masking behavior is
unchanged by this feature; it does not guarantee exclusion of caller tokens from
existing recording paths. Configure and evaluate those policies separately.

## Per-call request header mappings

Use **Per-call context → Configure mappings** in an upstream's edit screen to
forward selected HTTP headers from an agent's `tools/call` request. This works
with REST, Streamable HTTP MCP, and legacy SSE MCP upstreams. A mapping copies
values unchanged; using the same source and target name forwards the header
without renaming it.

```json
{
  "requestHeaderMappings": [
    {"source": "X-Agent-Token", "target": "X-Customer-Token", "required": true},
    {"source": "X-Chat-Session-Id", "target": "X-Session-Id"}
  ]
}
```

Mappings are an upstream setting, separate from `callerContext` metadata rules.
Only listed headers reach the selected upstream. Missing optional headers are
omitted; missing or empty required headers fail the tool call before dispatch.
Names are case-insensitive. Multiple values are preserved. Each mapped header is
limited to 8 KiB of values, and all mapped values together to 32 KiB; at most 16
rules are allowed. Control characters other than horizontal tabs are rejected.

Source and target names cannot be transport, session, gateway authentication,
or proxy identity headers (including `Authorization`, `Cookie`, `Mcp-*`,
`X-VMCP-*`, and `X-Forwarded-*`). Use a dedicated application header for a token
that the upstream validates. Mapping targets must be unique and cannot collide
with static upstream/operation headers or enabled REST caller-context mappings.
Headers named by the incoming `Connection` header cannot be mapped either.

Values belong to the current tool invocation; they are not stored in the MCP
session, added to shared clients, or sent with initialize, discovery, background
SSE connections, or other MCP methods. Retry/fallback attempts for that invocation
use the same values; all configured fallback endpoints must therefore belong to
the same trusted service. The upstream remains responsible for token validation.
Audit/log capture behavior is unchanged.

The API accepts `requestHeaderMappings` on create, PUT, PATCH, and declarative
apply/export. Omit it to preserve stored rules; send `[]` to clear them. The
configuration contains names and required flags only, never runtime values.
REST request previews show placeholders for mapped headers. Administrative
execution tests do not forward the administrator's headers; required mappings
must be tested through an actual MCP tool call.

New upstreams start with no request header mappings.

## Editing upstream configuration

Both MCP and REST details use transport, authentication, tool count, and recorded
health summary cards. Connection and identity settings appear first. Security and
shared headers, per-call context, and REST operations are separate expandable
sections. Header mappings are edited in a modal: **Use mappings** adds them to
the draft, **Cancel** discards modal edits, and **Save** persists the upstream.

## REST operation and schema workspaces

Open **Details** to inspect the HTTP request, visible inputs, response fields and
generated MCP definition. Browse the filtered operations with **Previous** and
**Next**. **Edit operation** opens a separate editor with **General**, **Parameters**,
**Request body**, **Response**, **Advanced** and **MCP preview** tabs. The MCP
preview shows the draft tool definition without sending a request. Parameter search helps with large input
lists. **Apply operation to upstream draft** updates the upstream draft; **Save** persists it.
Canceling an operation window discards changes made within that window.

Request and response schema buttons open a larger schema workspace. It has:

- **Example JSON**: generate from a raw REST body with either Merge (preserve
  existing constraints) or Replace (explicitly replace them after confirmation).
  Paste the raw REST response, not the MCP `structuredContent.result` wrapper.
- **Fields**: search by name, path or description; expand individual branches or
  all fields. Only expanded branches mount their controls. Edit types, descriptions,
  required flags and nullability. Response field projection is edited here too.
- **Schema JSON**: edit complex inline schemas directly or remove a schema.

**Check schema & example** reports schema errors and sample mismatches with JSON
paths before any upstream request is sent. **Apply schema** validates the schema,
any supplied example, and response field selections, then updates the operation
window. Schemas are limited to 64 KiB each, matching the backend. JSON Schema
references must be expanded inline. Browser checks do not replace backend
validation; a single example cannot establish every possible runtime response.
For example, an integer inferred from `1` rejects `1.5`; choose number when the
service can return decimals. Enable Allow null when a field may be null. Fields
remain optional until explicitly marked required.

Unknown types inferred from nulls or empty lists can be filled by a later example.
Merge keeps imported constraints and closed-object properties; if those rules
conflict with a new example, inspect the reported paths or explicitly choose
Replace. Replacement does not silently discard a response projection: stale
selected fields must be fixed or Full response selected before applying.

The OpenAPI import modal shows Available, Needs changes, and Already configured
counts and filters. Unselectable operations retain the exact server reason plus
an action to resolve it. Response import errors include the HTTP status and nested
schema property location when available. Unsupported constructs remain blocked;
other compatible operations can still be imported. Generated tool definitions can
be previewed before adding operations to the upstream draft.

A runtime response-schema mismatch identifies the configured schema location and
failed keyword. It does not include actual response values or dynamic object keys.
The error still warns that the operation may have completed; test execution and
normal REST calls are never automatically replayed to repair a schema mismatch.

### Browsing repository directories with a REST tool

For Bitbucket Data Center, configure one GET operation at `/rest/api/latest/projects/{projectKey}/repos/{repositorySlug}/browse/{path}`. In **Parameters**, set **Path mode** to **Relative path** on the final string parameter and clear **required**. An agent can omit `path` for the root or pass `src/main` to list the immediate contents of that directory. Use the returned child names for subsequent calls.

The API representation uses `"pathMode": "relative"` on that parameter. Send plain path segments. Leading or trailing slashes, empty or dot segments, backslashes, percent escapes and control characters are rejected. Other path parameters retain single-segment validation. An explicit default is used when the argument is omitted.

### Plain text REST responses

In **Edit REST operation → Response → Response format**, choose **Plain text** for endpoints that return diffs, logs or other UTF-8 text. For example, set a GET operation at `/reports/{id}/diff` to `"responseFormat": "text"` and leave the operation at `/reports/{id}` as JSON on the same upstream. Confirm the removal of any JSON response schema and selected fields when switching. The draft takes effect after saving the upstream.

vMCP sends `Accept: text/plain` for the text operation and returns the full successful response in `structuredContent.result` as a single string. JSON-looking text and line endings are preserved. An empty 200 or 204 response yields an empty string. Invalid UTF-8 and responses larger than 1 MiB return a tool error. The default response format is JSON.

### Inspect and edit saved upstreams

On **Tools**, choose a tool name or **Details**. MCP details show stored schemas.
**Discover from upstream** contacts the provider. The reload icon reads the stored
snapshot. REST operations also have a **Preview & test** tab in Details.

When editing, **Connection & identity** opens first. Expand other sections as
needed. Modified sections retain drafts when collapsed. Save becomes available
after changes, subject to permissions and validation.
