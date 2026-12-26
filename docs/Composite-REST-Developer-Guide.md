# Build a Composite REST plugin with vmcp-tools

An agent calls `financialSnapshot` with `{"customerId":"C42"}` and gets one
answer containing balances, credit exposure, a repayment amount and an offer.
You will write a Go handler, compile it to WebAssembly, publish a reviewed
package and expose just that tool through an authenticated virtual server.

[Providers](#1-prepare-five-rest-providers) · [Project](#2-create-the-project) ·
[Dependencies](#3-pin-the-ten-contracts) · [Handler](#4-write-the-handler) ·
[Tests](#5-test-the-call-sequence) · [Package](#6-verify-and-package) ·
[Publish](#7-publish-the-reviewed-version) · [Bindings](#8-bind-and-enable-the-tool) ·
[Smoke test](#9-call-the-virtual-server)

## 1. Prepare five REST providers

Use an isolated tenant with synthetic data. You need a management identity
that can read the REST catalogs, an administrator for publication and settings,
and a separate OAuth access token for the final agent call. You can stop after
packaging if another team manages the gateway.

Before the live test, have the operator [enable Composite REST](composite-embedded.md)
on every data plane. For this lab use `VMCP_COMPOSITE_MEMORY_MIB=256` and
`VMCP_COMPOSITE_MIN_IDLE=0`. A zero memory budget disables execution.
The stateless example in step 9 also requires `VMCP_MCP_20260728=1` on the
control plane and all data planes. Roll out these settings before testing.

Create five enabled, tenant-owned [REST upstreams](REST-Operations.md) with
two enabled, read-only operations each. You can also use
[WireMock upstreams](Mock-Upstreams.md) with one fixed HTTP 200 JSON response
per operation for C42. Wait for mock publication to become active. Keep the
provider URLs, TLS settings and credentials in vMCP.

Use the operation name as the dependency alias and path segment. For example,
`profile` is `GET /profile?id=C42`. Every operation takes a required string
query parameter `id`. Only `risk` takes a second required query parameter,
an integer named `available`. Configure each response as a JSON object with
all fields required, no additional properties and the types shown below.
Numbers are integers, products is an array of strings, and money is in
kuruş (100 per Turkish lira). Return the raw provider object without an MCP
envelope.

| Stage | Upstream | Operation | Query values | Example response |
|---|---|---|---|---|
| 1 | `bank-directory` | `profile` | `id=C42` | `{"name":"Demo 42","party":"P42","segment":"retail"}` |
| 2 | `bank-directory` | `portfolio` | `id=P42` | `{"account":"A42","currency":"TRY"}` |
| 3 | `bank-deposits` | `products` | `id=A42` | `{"products":["current","savings","card"]}` |
| 3 | `bank-deposits` | `balance` | `id=A42` | `{"depositKurus":1250042}` |
| 3 | `bank-cards` | `debt` | `id=A42` | `{"cardDebtKurus":80042}` |
| 3 | `bank-lending` | `limit` | `id=A42` | `{"limitKurus":3000042}` |
| 4 | `bank-lending` | `risk` | `id=A42&available=2920000` | `{"assessment":"R42","riskBand":"low"}` |
| 5 | `bank-planning` | `schedule` | `id=R42` | `{"nextPaymentKurus":20042}` |
| 5 | `bank-cards` | `rewards` | `id=R42` | `{"points":292}` |
| 5 | `bank-planning` | `offer` | `id=R42` | `{"offer":"flexible-savings"}` |

The first two calls resolve the customer to a party and then an account.
The next four only need the account, so they can run together. Subtract
card debt from the limit to get `3000042 - 80042 = 2920000`. The risk
service consumes that value and returns the assessment ID used by all three
final calls. A failed step ends the tool call. Returning zero debt after a
provider error would produce a misleading offer.

## 2. Create the project

These commands use Bash, Go 1.27.5, CLI v2.0.2, SDK v1.0.0, Python 3 and
curl. Run the blocks in order in the same shell. Start in a writable parent
directory outside another Go module. The example module path must match
the imports below. If you change it, update every generated-client import.

```bash
go version
go install github.com/bishoku/vmcp-tools/cli/v2/cmd/vmcp-tools@v2.0.2
bindir=$(go env GOBIN)
export PATH="${bindir:-$(go env GOPATH)/bin}:$PATH"
vmcp-tools version
vmcp-tools composite-rest initialize example.org/customer-financial-snapshot --example lookup
cd customer-financial-snapshot
cr() { vmcp-tools composite-rest "$@" --non-interactive; }
cr status -o json
```

Read `AGENT.md` and the generated `SKILL.md` files under
`.agents/skills/vmcp-compose`, `vmcp-sdk` and `vmcp-verify`. They describe
catalog inspection, the SDK and verification for the installed CLI.
The starter tool demonstrates the project layout. We will remove it after
adding the replacement.

Register the **control plane** base URL without `/api/v1`. Replace the example
host. For a private CA, add `--ca-file /path/to/ca.pem` to `set-context`.

```bash
vmcp-tools config set-context finance-dev --server https://control.example.org
vmcp-tools config use-context finance-dev
vmcp-tools config current-context
vmcp-tools auth login
vmcp-tools auth status
```

Login prompts for a management token and uses the OS keyring. In CI, skip
login and inject `VMCP_MANAGEMENT_TOKEN` from the job's secret store for
the intended context only. It takes precedence over the keyring. Never put
tokens in source, fixtures or shell history.

## 3. Pin the ten contracts

```bash
cr dependency search --tenant --upstream bank-directory
cr dependency inspect bank-directory profile --tenant --depth 2
cr tool add snapshot
cr dependency add profile --upstream bank-directory --operation profile --tool snapshot --tenant
cr tool remove lookup --dry-run
```

Confirm that only the starter tool will be removed. The following loop
uses the suffix after the colon as both the alias and operation name.

```bash
cr tool remove lookup
for pair in directory:portfolio deposits:products deposits:balance cards:debt \
            lending:limit lending:risk planning:schedule cards:rewards planning:offer
do
  op=${pair#*:}
  cr dependency add "$op" --upstream "bank-${pair%:*}" \
    --operation "$op" --tool snapshot --tenant || break
done
cr dependency diff --check --tenant -o json
cr status --tool snapshot -o json
```

Confirm that all ten aliases are present. Inspect `contracts/risk.json` and
the Go package in `internal/gen/dependencies/risk`. The client should accept
`ID string` and `Available int64`. If the shape differs, inspect the operation
and correct the provider schema before proceeding. The pins describe the
contract used to build the plugin. The administrator selects the runtime
providers separately in step 8.

In `vmcp.yaml`, set the description under `tools.snapshot`. Preserve the
generated dependency list and the top-level dependency mappings.

```yaml
description: Return a synthetic customer's financial snapshot. All amounts are in kurus.
```

## 4. Write the handler

Replace `internal/tools/snapshot/handler.go` with the following code.
A generated `Call` waits for its result. A generated `Request` describes
one member of a batch and where to decode its result. Each `c.Parallel`
waits for its batch before the next statement runs. Use a distinct output
variable per request. Keep customer data local because the runtime reuses
WASM instances.

```go
package snapshot

import (
	"errors"

	"example.org/customer-financial-snapshot/internal/gen/dependencies/balance"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/debt"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/limit"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/offer"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/portfolio"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/products"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/profile"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/rewards"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/risk"
	"example.org/customer-financial-snapshot/internal/gen/dependencies/schedule"
	"github.com/bishoku/vmcp-tools/sdk"
)

type Input struct {
	CustomerID string `json:"customerId" description:"Synthetic customer ID, for example C42"`
}

type Output struct {
	CustomerID       string   `json:"customerId"`
	Name             string   `json:"name"`
	Segment          string   `json:"segment"`
	Account          string   `json:"account"`
	Currency         string   `json:"currency"`
	Products         []string `json:"products"`
	DepositKurus     int64    `json:"depositKurus"`
	CardDebtKurus    int64    `json:"cardDebtKurus"`
	LimitKurus       int64    `json:"limitKurus"`
	AvailableKurus   int64    `json:"availableKurus"`
	RiskBand         string   `json:"riskBand"`
	NextPaymentKurus int64    `json:"nextPaymentKurus"`
	Points           int64    `json:"points"`
	Offer            string   `json:"offer"`
}

// Each wave depends on a key or decision from the previous wave.
// A partial result must never be presented as a complete financial snapshot.
func Handle(c sdk.Context, in Input) (Output, error) {
	if in.CustomerID == "" {
		return Output{}, errors.New("customer ID required")
	}
	customer, err := profile.Call(c, profile.Input{ID: in.CustomerID})
	if err != nil {
		return Output{}, err
	}
	if customer.Party == "" {
		return Output{}, errors.New("missing party")
	}
	book, err := portfolio.Call(c, portfolio.Input{ID: customer.Party})
	if err != nil {
		return Output{}, err
	}
	id := book.Account
	if id == "" || book.Currency != "TRY" {
		return Output{}, errors.New("TRY account required")
	}
	var holdings products.Output
	var cash balance.Output
	var card debt.Output
	var credit limit.Output
	if err := c.Parallel(
		products.Request(products.Input{ID: id}, &holdings),
		balance.Request(balance.Input{ID: id}, &cash),
		debt.Request(debt.Input{ID: id}, &card),
		limit.Request(limit.Input{ID: id}, &credit),
	); err != nil {
		return Output{}, err
	}
	available := credit.LimitKurus - card.CardDebtKurus
	decision, err := risk.Call(c, risk.Input{ID: id, Available: available})
	if err != nil {
		return Output{}, err
	}
	key := decision.Assessment
	if key == "" {
		return Output{}, errors.New("missing assessment")
	}
	var due schedule.Output
	var benefits rewards.Output
	var savings offer.Output
	if err := c.Parallel(
		schedule.Request(schedule.Input{ID: key}, &due),
		rewards.Request(rewards.Input{ID: key}, &benefits),
		offer.Request(offer.Input{ID: key}, &savings),
	); err != nil {
		return Output{}, err
	}
	return Output{
		CustomerID: in.CustomerID,
		Name: customer.Name,
		Segment: customer.Segment,
		Account: id,
		Currency: book.Currency,
		Products: holdings.Products,
		DepositKurus: cash.DepositKurus,
		CardDebtKurus: card.CardDebtKurus,
		LimitKurus: credit.LimitKurus,
		AvailableKurus: available,
		RiskBand: decision.RiskBand,
		NextPaymentKurus: due.NextPaymentKurus,
		Points: benefits.Points,
		Offer: savings.Offer,
	}, nil
}
```

## 5. Test the call sequence

Replace the generated files under `internal/tools/snapshot`. Start with
`testdata/success.json`. Each inner array is one SDK batch. A scenario
checks the dependency names, arguments, grouping and final output without
contacting the providers. The `want` object is the Go tool result before
the gateway wraps it.

```json
[{
  "name": "portfolio-42",
  "input": {"customerId":"C42"},
  "batches": [
    [
      {"name":"profile","args":{"id":"C42"},"reply":{"name":"Demo 42","party":"P42","segment":"retail"}}
    ],
    [
      {"name":"portfolio","args":{"id":"P42"},"reply":{"account":"A42","currency":"TRY"}}
    ],
    [
      {"name":"products","args":{"id":"A42"},"reply":{"products":["current","savings","card"]}},
      {"name":"balance","args":{"id":"A42"},"reply":{"depositKurus":1250042}},
      {"name":"debt","args":{"id":"A42"},"reply":{"cardDebtKurus":80042}},
      {"name":"limit","args":{"id":"A42"},"reply":{"limitKurus":3000042}}
    ],
    [
      {"name":"risk","args":{"id":"A42","available":2920000},"reply":{"assessment":"R42","riskBand":"low"}}
    ],
    [
      {"name":"schedule","args":{"id":"R42"},"reply":{"nextPaymentKurus":20042}},
      {"name":"rewards","args":{"id":"R42"},"reply":{"points":292}},
      {"name":"offer","args":{"id":"R42"},"reply":{"offer":"flexible-savings"}}
    ]
  ],
  "want": {
    "customerId": "C42",
    "availableKurus": 2920000,
    "name": "Demo 42",
    "segment": "retail",
    "account": "A42",
    "currency": "TRY",
    "products": [
      "current",
      "savings",
      "card"
    ],
    "depositKurus": 1250042,
    "cardDebtKurus": 80042,
    "limitKurus": 3000042,
    "riskBand": "low",
    "nextPaymentKurus": 20042,
    "points": 292,
    "offer": "flexible-savings"
  }
}]
```

Replace `handler_test.go` with two native tests. The first replays the fixture
and checks the five batch sizes. The second makes the first provider fail
and verifies that the handler stops immediately.

```go
package snapshot

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/bishoku/vmcp-tools/sdk"
)

func TestSnapshot(t *testing.T) {
	raw, err := os.ReadFile("testdata/success.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input   Input
		Want    Output
		Batches [][]struct {
			Name  string
			Reply json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("missing fixture")
	}
	sizes := []int{1, 1, 4, 1, 3}
	for _, tc := range cases {
		step := 0
		c := sdk.Context{Batch: func(req []sdk.Request) ([]json.RawMessage, error) {
			if step >= len(sizes) || step >= len(tc.Batches) ||
				len(req) != sizes[step] || len(tc.Batches[step]) != len(req) {
				t.Fatalf("unexpected batch %d", step+1)
			}
			replies := make([]json.RawMessage, len(req))
			for i, r := range req {
				expected := tc.Batches[step][i]
				if r.Name != expected.Name {
					t.Fatalf("got %s, want %s", r.Name, expected.Name)
				}
				replies[i] = expected.Reply
			}
			step++
			return replies, nil
		}}
		got, err := Handle(c, tc.Input)
		if err != nil || step != len(sizes) || !reflect.DeepEqual(got, tc.Want) {
			t.Fatalf("got %+v after %d batches, error %v", got, step, err)
		}
	}
}

func TestUnavailable(t *testing.T) {
	calls := 0
	c := sdk.Context{Batch: func([]sdk.Request) ([]json.RawMessage, error) {
		calls++
		return nil, errors.New("unavailable")
	}}
	if _, err := Handle(c, Input{CustomerID: "C42"}); err == nil || calls != 1 {
		t.Fatal("expected first dependency to stop execution")
	}
}
```

## 6. Verify and package

Run these commands from the plugin root. Review the generated changes before
applying them. Stop on command failures and inspect diagnostics even on success.

```bash
gofmt -w internal/tools/snapshot/*.go
go mod tidy
cr generate --diff
cr generate
cr tool describe snapshot
cr test --tool snapshot
cr mock --lint --tool snapshot -o json
```

Check that the tool takes `customerId` and lists ten dependencies. Run the
full verification and keep the report outside the source tree.

```bash
report=$(mktemp)
cr verify --compiler go --require-tests -o json >"$report" && cat "$report"
```

Expect two passed native tests, zero skipped tests and one passed scenario.
Check all stages and warnings. For stronger coverage, add a second customer
with different IDs and amounts, then test a missing assessment and a failed
batch. This catches stale state and accidental partial results.

```bash
cr build --compiler go
cr validate dist/plugin.vmcp
cr mock --package dist/plugin.vmcp
```

The packaged mock runs the compiled module against the fixtures. It cannot
verify gateway permissions, network reachability or live response schemas.
Commit the source, tests, manifest, pinned contracts, generated Go and Go
module files together. Exclude credentials and `dist/`.

## 7. Publish the reviewed version

Publish only to the intended tenant with an authorized management identity.
Use your actual HTTPS source repository URL. vMCP records it as provenance.
Check the active context again, especially if you switched credentials.

```bash
vmcp-tools config current-context
vmcp-tools auth status
cr dependency diff --check --tenant -o json
digest=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["sha256"])' "$report")
printf 'Reviewed package SHA-256 %s\n' "$digest"
```

After reviewing the digest, run the following command once. The `--yes`
flag confirms the upload. The digest guard stops publication if the rebuilt
package differs from the reviewed version.

```bash
repository=https://github.com/YOUR-ORG/customer-financial-snapshot
cr publish --compiler go --repository "$repository" --scope tenant \
  --yes --expect-sha256 "${digest:?verify first}" -o json
```

Record the returned plugin ID, version and SHA-256. Compare the digest with
the report. For changed code, increment `version` in `vmcp.yaml` and repeat
verification and publication. Keep the previous version available for rollback.

## 8. Bind and enable the tool

The CLI upload registers a catalog version. Complete the runtime configuration
in the control plane. See [Composite REST publication](REST-API.md#composite-rest-publication)
for the corresponding API.

1. Open **Upstreams → Manage plugins**. Select `customer-financial-snapshot`
   version `0.1.0` and verify its digest. Under **View version → Edit settings**,
   set the limits below and enable the version.
2. Choose **Add composite REST**. Create `bank-snapshot` under the tenant,
   select that exact version and choose only `snapshot`.
3. Bind each dependency to the upstream and operation in the table in step 1.
   For example, `debt` maps to `bank-cards / debt`. Bind all ten dependencies,
   save, and enable the composite upstream.
4. Create the [virtual server](Virtual-Servers.md) `customer-finance` with
   authentication required. Select only `bank-snapshot / snapshot`, set its
   public alias to `financialSnapshot`, save and enable it.
5. Grant a test [OAuth identity](OAuth-for-Agents.md) access to this virtual
   server. Check each data-plane replica's private `/readyz` for pending
   publications or invalid tools before sending traffic.

| Setting | Lab value | Reason |
|---|---:|---|
| Calls | 10 | Counts all ten dependency requests across five batches |
| Parallel | 4 | Largest batch |
| Memory | 32 MiB | Linear memory limit per WASM instance |
| Timeout | 3000 ms | Budget for the whole invocation |

Check the [runtime pool budget](composite-embedded.md) separately. For
example, a 256 MiB pod budget can reserve at most eight 32 MiB instances
if no other plugin consumes that budget. A replica can run multiple requests
concurrently.

## 9. Call the virtual server

Use the **data plane** URL and a short-lived agent access token supplied in
`AGENT_TOKEN`. This example uses the [stateless MCP protocol](MCP_PROTOCOL_CONTRACT.md)
version `2026-07-28`. It sends client metadata on every request. The header
method and tool name must match the JSON body.

```bash
endpoint=https://data.example.org/mcp/v1/virtual/customer-finance
mcp_request() {
  curl --fail-with-body --silent --show-error "$endpoint" \
    -H "Authorization: Bearer ${AGENT_TOKEN:?provide an agent token}" \
    -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2026-07-28' \
    -H "Mcp-Method: $1" "${@:2}" --data-binary @-
}
mcp_request tools/list <<'JSON'
{
  "jsonrpc":"2.0","id":1,"method":"tools/list",
  "params":{"_meta":{
    "io.modelcontextprotocol/protocolVersion":"2026-07-28",
    "io.modelcontextprotocol/clientCapabilities":{},
    "io.modelcontextprotocol/clientInfo":{"name":"finance-demo","version":"1"}
  }}
}
JSON
```

Confirm that only `financialSnapshot` is listed, then invoke it.

```bash
mcp_request tools/call -H 'Mcp-Name: financialSnapshot' <<'JSON'
{
  "jsonrpc":"2.0","id":2,"method":"tools/call",
  "params":{
    "name":"financialSnapshot","arguments":{"customerId":"C42"},
    "_meta":{
      "io.modelcontextprotocol/protocolVersion":"2026-07-28",
      "io.modelcontextprotocol/clientCapabilities":{},
      "io.modelcontextprotocol/clientInfo":{"name":"finance-demo","version":"1"}
    }
  }
}
JSON
```

Check for a JSON-RPC `error` or `result.isError` even on HTTP 200.
Compare `result.structuredContent.result` with the fixture's `want` object.
You should see account `A42`, available credit `2920000`, risk band `low`
and offer `flexible-savings`.

## Diagnose a live call

- **Missing operations.** Check the context, management token assignments,
  tenant ownership, operation status and [binding rules](Composite-REST.md).
  A successful local mock uses the pinned contracts even if a live provider changed.
- **Wrong result.** Check that `risk` receives the account ID and computed
  amount, and the last three operations receive the assessment ID. Check
  integer fields and response envelopes before changing the Go types.
- **Unexpected latency.** With [tracing](OBSERVABILITY.md) enabled, follow
  the virtual tool to the ten REST operations and their HTTP requests.
  Look for four overlapping calls followed by `risk`, then three overlapping
  calls. Compare the longest member of each parallel group with the total.
  Summing nested or overlapping spans double-counts time.
- **Missing payloads.** In an isolated synthetic lab, enable request and
  response capture globally, on the virtual server and on all ten underlying
  operations. A complete successful call should yield two virtual events
  and twenty `composite/step` events. The composite has no separate payload
  setting. Check [audit policy](Audit-Log.md) and allow for asynchronous
  writes in relax mode. Restore the previous capture settings after the lab.
- **Failed rollout.** Select the earlier plugin version, check its bindings
  and limits, save, wait for replica readiness and repeat both smoke tests.
