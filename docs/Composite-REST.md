# Combine REST calls in one tool

A Composite REST upstream exposes selected tools from one versioned Go plugin.
Each tool names its dependencies. You bind those names to saved REST operations.
The agent calls a normal virtual-server tool. The gateway runs the WebAssembly
module locally and makes the HTTP requests with the provider's credentials,
TLS settings, policy and shared quota.

For a complete Go project with ten dependencies, follow the
[Composite REST developer guide](Composite-REST-Developer-Guide.md). It uses
CLI v2 to generate clients, test a WASM package and publish it to the catalog.

## Example — customer overview

The [gateway example](../tests/composite/customer) includes two tools
in one package. The overview tool looks up an account, fetches orders and
payments in parallel and checks risk only when money is overdue.

```mermaid
sequenceDiagram
    participant A as Agent
    participant G as Virtual server and plugin
    participant C as Customers
    participant B as Billing
    A->>G: Call overview with customer ID
    G->>C: Look up customer
    C-->>G: Account
    par Independent requests
        G->>C: Orders for account
        C-->>G: Order count
    and
        G->>B: Payments for account
        B-->>G: Overdue amount
    end
    opt Overdue amount is positive
        G->>B: Risk for account
        B-->>G: Risk level
    end
    G-->>A: One tool result
```

## 1. Prepare the gateway and providers

Set a positive `VMCP_COMPOSITE_MEMORY_MIB` on every data-plane replica and
roll out the change. Zero disables execution. Start with
`VMCP_COMPOSITE_MIN_IDLE=0` and [size the pools](composite-embedded.md) before
warming instances. For the local fixtures, follow the [manual lab](../deploy/manual/README.md)
and import [customers](../deploy/manual/customers.json) and
[billing](../deploy/manual/billing.json) as separate [REST upstreams](REST-Operations.md).

## 2. Build and verify the exact artifact

Install [CLI v2.0.2](https://github.com/bishoku/vmcp-tools/releases/tag/cli/v2.0.2)
with Go 1.27.5. The CLI module path includes `/cli/v2`. The fixture pins
SDK v1.0.0 separately and uses ABI `c1`. These commands explicitly select
the Go compiler for both checking and building, so this walkthrough runs
without TinyGo or Binaryen.

Run from the vMCP checkout root. Work on a temporary copy to keep the
fixture clean. Use the printed path for the upload in step 3.

```sh
set -e
go install github.com/bishoku/vmcp-tools/cli/v2/cmd/vmcp-tools@v2.0.2
bindir=$(go env GOBIN)
export PATH="${bindir:-$(go env GOPATH)/bin}:$PATH"
vmcp-tools version
demo=$(mktemp -d)
cp -R tests/composite/customer "$demo/customer"
(
  cd "$demo/customer"
  export GOWORK=off
  go mod tidy
  vmcp-tools composite-rest test
  vmcp-tools composite-rest check --compiler go
  vmcp-tools composite-rest build --compiler go
  vmcp-tools composite-rest validate plugin.vmcp
  vmcp-tools composite-rest mock --package plugin.vmcp
)
echo "$demo/customer/plugin.vmcp"
```

Expect three passing scenarios from `mock.json` — `overview paid`,
`overview overdue` and `account lookup`. The mock executes the compiled
package against the scripted responses before you upload it.

| Project | Tool definitions | Package path |
|---|---|---|
| Customer gateway fixture | Explicit `plugin.json` manifest and WASI exports | `plugin.vmcp` |
| [New CLI v2 project](Composite-REST-Developer-Guide.md) | `vmcp.yaml`, Go handlers and generated exports | `dist/plugin.vmcp` |

For a new project, follow the developer guide to initialize the module,
pin provider contracts and publish with `vmcp-tools composite-rest publish`.
If you already published through the CLI, skip the manual upload below and
select the registered version. Either workflow still requires runtime bindings.

Keep provider URLs and credentials out of the plugin. Test conditional skips,
provider errors and repeated calls with different inputs. Keep request data
local to the handler. The SDK reset cannot erase arbitrary globals or guarantee
memory isolation between successive callers. Only load reviewed code.

## 3. Register a version and bind each tool

1. As a platform administrator open **Upstreams → Manage plugins → Upload plugin**.
   Upload `plugin.vmcp`, supply the HTTPS source repository URL and choose
   tenant or team visibility. The URL records provenance. vMCP does not fetch
   it or verify a signature against it.
2. Review limits and enable the version. Allow at least four calls and two
   parallel requests for the example. Use **View version → Edit settings**
   for later changes. A code change needs a new package version.
3. Choose **Add composite REST**, select the owner and exact version, then
   select the tools. Bind dependencies separately for each selected tool,
   even when the names repeat or a branch rarely executes.

| Tool | Dependency | REST upstream | Original operation |
|---|---|---|---|
| account | customer | customers | customer |
| overview | customer | customers | customer |
| overview | orders | customers | orders |
| overview | payments | billing | payments |
| overview | risk | billing | risk |

## 4. Publish and test

1. Save and enable the composite upstream. New definitions start disabled.
   Add the desired tools to a [virtual server](Virtual-Servers.md) and save.
   The underlying REST tools need no separate public exposure.
2. Check each replica's private `/readyz` composite counts. Discover the actual
   alias with `tools/list`. In the lab, call overview with `{"id":"A"}` and
   then `{"id":"C"}`. Only the second should include a risk lookup.
   Compare the two [audit timelines](Audit-Log.md).

## When an operation is missing

Check the owner first. Plugin visibility determines which versions are
selectable. The composite upstream's owner determines which providers it can use.

| Composite owner | Eligible providers |
|---|---|
| Team | That team's REST upstreams, including when using a tenant-visible plugin |
| Tenant | REST upstreams in this tenant. Binding a team's provider requires tenant-wide `upstreams.connection.update`. |

The editor also needs the relevant provider permissions. Both source and
operation must be enabled. Only GET operations marked read-only qualify.
An effective **Not read-only** override, identity requirement, step-up or
approval excludes the target. Check tool overrides before upstream defaults.
Do not relax a provider's security requirements just to make it selectable.

If a saved selection needs review, inspect ownership, provider contracts
and the pinned version. Rebind and save as needed. A green gateway probe
alone cannot confirm that a particular tool is available.

## Operate and automate

- [Publication API](REST-API.md#composite-rest-publication) covers permissions,
  revision checks and the current GitOps boundary. Preserve packages separately.
- [Runtime guide](composite-embedded.md) covers reset failures, memory limits,
  version changes, pool retirement and rollback.
- [Rate limits](Rate-Limits.md) explains how multiple steps consume provider
  capacity. [Observability](OBSERVABILITY.md#embedded-wasm-pools) covers scaling.

## Remove an unused version

As a platform administrator, open **Upstreams → Manage plugins → View version**.
Check the mappings for the exact version and scope. Move or remove every upstream
that references it, including disabled definitions. Choose **Delete version**
and confirm. To keep the settings history for later use, disable the version instead.

Deletion removes the registration and its settings history. The package is
removed after its last registration is deleted. Existing audit events remain
subject to normal retention.
