# Publish a REST operation as an MCP tool

Use one REST operation when a single HTTP exchange can answer the agent.
For branching or parallel requests, start with the individual operations here,
then [compose them](Composite-REST.md).

## 1. Define the provider and operation

Create a REST API upstream. Set its base URL, credentials and trust settings.
The gateway must be able to reach that URL from its own network. For a private
address, review [egress permissions](MCP_NETWORK_SECURITY.md) and [TLS](Upstream-TLS.md).

Add an operation or [import OpenAPI](Upstreams.md#import-openapi--swagger-definitions).
For example, use a base URL of `https://customers.example.org/api`, name the
operation `lookup` and set its method and path to `GET /customers/{id}`.
Give the tool a description that tells the agent which identifier to supply.

Mark **Read-only operation** only after checking the service's behavior.
Import does not infer safety from GET. Invocation security inherits the REST
classification unless a tool or upstream rule overrides it. Read-only also
affects policy and retry decisions. It grants no access by itself.

## 2. Decide what crosses the boundary

```mermaid
flowchart TD
    A["Agent arguments"] --> B["Validate tool input"]
    B --> C["Map path, query, headers and optional body"]
    C --> D["Send to the configured provider"]
    D --> E["Check the REST response"]
    E --> F["Select approved fields and build the MCP result"]
```

| Editor area | Example | Check before saving |
|---|---|---|
| Parameters | Required string `id` in the path | A missing ID must fail. Keep leading zeros by using a string. |
| Query | Optional `locale` | Decide whether the caller can override it. A fallback applies when omitted. |
| Request schema | Leave empty for this GET | For a JSON write, describe the HTTP body separately from path and query arguments. |
| Response schema | Paste a synthetic raw provider response | Review required fields, nullable values, arrays and types. One sample cannot express every valid response. |
| Response selection | Return only `account` and `displayName` | Test that internal fields stay out of the tool result. An empty selection returns the full response. |

For this example, the agent supplies `{"id":"0042"}`. The gateway sends
`GET /api/customers/0042`. If the service returns
`{"account":"A","displayName":"Ada","internalNote":"private"}`, use
[field selection](Upstreams.md#select-the-fields-returned-to-agents) to exclude
`internalNote`. Review capture and masking separately before handling real data.

Use **Example JSON** for a starting schema, **Fields** to refine it and
**Schema JSON** for complex constraints. Inspect the generated MCP schema.
Keep secrets in the provider's protected settings. Never paste production
credentials into examples or descriptions.

## 3. Verify and publish

1. Apply the operation to the upstream draft. Save the upstream itself.
2. Check that both the upstream and operation are enabled. Preview the mapped
   request. An explicit live test can contact the service and change data.
3. Select the operation on a [virtual server](Virtual-Servers.md). Save and
   request `tools/list` using the intended agent identity. Call the exposed
   name and inspect the result and [audit details](Audit-Log.md).
4. If this operation exists only as a composite dependency, bind it directly
   to the plugin tool. You can leave it out of the public selection.

| Symptom | Next check |
|---|---|
| Unexpected body or missing input | [Request mapping](Upstreams.md#diagnose-rest-request-body-mapping) and [fixed values](Upstreams.md#fixed-parameters-and-fallback-values) |
| Connection fails | [Connection diagnostics](Upstreams.md#diagnosing-rest-connection-failures) |
| Operation absent in the binding editor | [Dependency eligibility](Composite-REST.md#when-an-operation-is-missing) |
| Direct and composite calls slow down together | [Shared target quotas](Rate-Limits.md) and [gateway metrics](OBSERVABILITY.md) |

See the [full REST reference](Upstreams.md#rest-api-upstreams) for imports,
caller context, mocks, schema restrictions and automation.
