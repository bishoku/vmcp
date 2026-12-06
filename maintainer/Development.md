# Development

## Layout

```
api/openapi.yaml   REST contract
core/              Go module (github.com/bishoku/vmcp/core)
  cmd/             control-plane, data-plane, fixture-mcp
  internal/        store, controlplane, virtual (data plane), upstream (MCP clients), mcp, policy, pii, resilience,
                   ratelimit, health, tlsconf, oidc, secrets, ...
  migrations/      historical v2 fixtures for regression tests
  migrations/v3/   forward-only v3 SQL migrations (embedded, contiguous from 00001)
web/               React + Vite + Tailwind UI
deploy/            Docker Compose
```

## Database changes

Until v3 ships, edit `core/migrations/v3/00001_v3.sql` directly. On incompatible
changes bump the baseline discriminator in that file and the startup check
together. Test refusal of previous development layouts. Preserve the migration
revision at 1 during this period. Freeze the baseline at release.

Add subsequent installation changes under `core/migrations/v3`. The first file creates
the schema marker. Subsequent files use consecutive five-digit prefixes and
contain transactional SQL only. The runner owns the transaction, advisory lock
and revision update. Keep released revisions immutable. Do not add a path that
runs the parent directory's Goose history in production. Historical tests use
that package to construct real v2 fixtures, including the refusal test.

## Run tests

```sh
docker compose -f deploy/docker-compose.yml up -d postgres
export VMCP_TEST_DATABASE_URL='postgres://vmcp:vmcp@localhost:5432/vmcp_test?sslmode=disable'
cd core && go test -race -count=1 ./...
```

Database-backed suites skip without `VMCP_TEST_DATABASE_URL`. With `VMCP_TEST_REDIS_URL=redis://localhost:6379/0` the Redis
rate-limit test also runs. Integration tests in `core/internal/e2e` and `core/internal/controlplane` spin up real fixture
upstreams (including TLS/mTLS with generated certificates) and one or two data-plane nodes.

### Composite release checks

Use the vmcp-tools commit pinned in the `composite-sdk` job in
[ci.yml](../.github/workflows/ci.yml). The pin must be publicly readable before
running PR checks, including forks. Never give PR jobs a private repository token.
When updating the pin, review the SDK changes and run the following from the
vMCP root with TinyGo 0.45.0 and Binaryen 134.a on PATH.

```sh
fixture_dir=$(mktemp -d)
export VMCP_TEST_RESET_PLUGIN="$fixture_dir/plugin.vmcp"
export VMCP_TEST_PLUGIN="$VMCP_TEST_RESET_PLUGIN"
scripts/build-composite-fixture.sh ../vmcp-tools "$VMCP_TEST_RESET_PLUGIN"
make composite-pods
```

The builder compares both repositories' contracts, tests the SDK and CLI,
builds the two-tool template, validates it and runs mock cases against the
actual package. All CI consumers use that same artifact. Keep it outside
the checkout. Remove the temporary directory after verification.

The protected `core` check requires four successful jobs. The SDK job
produces one shared fixture. Linux `control-integration` runs the control-plane
race suite on its own PostgreSQL and Redis runner. In parallel,
`core-integration` tests all other packages and runs the SQL, recovery and
security checks. Each suite rejects skips. The final gate joins both JSON
reports and requires explicit passes for upload, SDK reuse, gateway execution
and system CA trust. Keep the package split exhaustive when moving tests.
The separate `composite-pods` job runs the
[replica test](../docs/composite-embedded.md#test-replica-convergence) using
Docker, kind and kubectl. Only that script builds with `-tags compositepods`
and provisions the disposable database for permission changes. Running
`go test ./...` alone does not exercise that cluster.

## UI and API tooling

```sh
cd web && npm ci && npm run dev        # proxies /api and /auth to :8081
npm run lint && npm run build
npx @redocly/cli lint api/openapi.yaml
```

## Conventions

- API first: UI features must exist in the API and OpenAPI document, and in export/apply where relevant.
- Add a migration for schema changes (`core/migrations`, next number); operational tables must not have revision triggers.
- Never log or return secrets. No option to disable TLS verification. Core features must not need Redis.
- See [CONTRIBUTING.md](https://github.com/bishoku/vmcp/blob/main/CONTRIBUTING.md).

## UI-first manual testing

[benchmark/](../benchmark/README.md) provides a separate Compose project with
PostgreSQL, Redis, imported Keycloak users, two data planes behind nginx and three
synthetic MCP servers. It starts with empty vMCP configuration. Run its optional
smoke check and fixture unit tests independently from the core verification gate.

## Public MCP connection URL in the UI

The API supplies each virtual server's MCP endpoint path. The UI combines it with
runtime `window.__VMCP_CONFIG__.publicGatewayURL` (or the development fallback
`VITE_PUBLIC_GATEWAY_URL`), an explicit public gateway base URL, instead of guessing
an origin or port. Without a valid base URL the UI displays only the path, disables
copying a full endpoint, and explains the missing configuration.

For local Vite development, add `VITE_PUBLIC_GATEWAY_URL=http://localhost:8080` to
`web/.env` (use your actual data-plane/gateway address). For the web Docker image:

```sh
docker build --build-arg VITE_PUBLIC_GATEWAY_URL=https://mcp.example.com -t vmcp/web:local web
```

This is public, non-secret **build-time** configuration; rebuild the image after
changing it. The manual-test Compose stack sets `http://localhost:8800`. The
`deploy/docker-compose.yml` web build uses `VMCP_PUBLIC_URL`, defaulting to
`http://localhost:8080`. Use the browser-reachable gateway address, not an internal
container hostname. HTTP is for local development; production should use HTTPS.

### Frontend interaction and authentication

The UI prefers SSO when configured. Token login keeps the credential only in
memory: reloading or closing the tab requires signing in again, and legacy
`vmcp.adminToken` local storage is removed on startup. Nothing persists form drafts
or write-only credentials to browser storage.

Dirty editors guard dismissal, entity switching, route navigation, browser Back,
sign-out and page unload. Failed writes retain their draft; a stale-version error
offers an explicit discard-and-reload action rather than overwriting newer data.
Session or claim expiry clears protected configuration and open drafts. Token
reauthentication and SSO reload permitted data; failed mutations are never
automatically replayed after authentication or conflicts.

Non-administrator viewer/editor/team/custom identities receive configuration
access only through explicit current role assignments or verified claim mappings.
Resource and field permissions govern reads and writes; the UI obtains self-only
capability decisions from the server. Platform administrator identity remains
deployment-controlled, and operational role assignments cannot mint it. See
[SSO and RBAC](../docs/SSO-and-RBAC.md) for the enforced authorization model.
Independent page catalogs report partial failures and offer refresh; obsolete
reads are cancelled and ignored even if a source completes after cancellation.
Audit filters debounce reads and protect against out-of-order responses.

Run `npm --prefix web run <script>` with each of `test`, `lint`, `build`,
`validate:api` and `test:browser` for frontend verification.
Browser tests use mocked APIs; the separate `test:live` suite exercises a disposable
stack. See the verification instructions below.


### Guided setup and connections

See [Connections and setup](../docs/Connections-and-Setup.md) for the configuration flow,
focused virtual-server views, explicit SDK verification and browser CORS setup.
The MCP SDK is now a runtime dependency; its verification module loads only on
request. Playwright sets an explicit loopback gateway URL and mocks MCP traffic.
The demo proxy CORS regression runs separately with
`python3 benchmark/test_gateway_cors.py` using an isolated Docker container.

The production web image listens on port 8080 as an unprivileged user. Set
`VMCP_CONTROL_PLANE_URL` at container startup to configure its nginx proxy. Mount
a public `/usr/share/nginx/html/runtime-config.js` containing
`window.__VMCP_CONFIG__ = {"publicGatewayURL":"https://mcp.example.com"};` to reuse
one image across environments. The Helm chart manages this ConfigMap for you.


## Verification scope

Unit/component regressions cover relationship semantics, inactive credentials,
anonymous access, alias/policy display, missing objects, partial failures, large
edge sets, saved views, setup steps, activity windows and SDK message sequences.
Chromium regressions cover keyboard inspection, configuration deep links, dirty
navigation and deliberate discovery using a separate gateway credential.
`python3 benchmark/test_gateway_cors.py` runs an isolated Nginx CORS regression
with Docker and removes its temporary container. It does not modify the demo stack.
These checks do not replace live-stack, responsive or accessibility testing.




## Frontend verification

From the repository root:

```sh
npm --prefix web run test
npm --prefix web run lint
npm --prefix web run build
npm --prefix web run validate:api
npm --prefix web run test:browser
npm --prefix web run test:live
```

Install dependencies with `npm --prefix web ci` and install Chromium with
`cd web && npx playwright install chromium` before browser checks. Standard browser
tests mock API responses to exercise draft recovery, permissions, keyboard flows,
audit investigation and layouts at 375/768/1440px. They capture screenshots in
`web/test-results/` and check selected theme contrast pairs; they are not a complete
accessibility audit or pixel-diff suite.

`test:live` requires Python 3, Docker with Compose supporting `--wait` and JSON
configuration, and enough capacity to build/run the full demo. It resolves
`benchmark/compose.yaml` into a uniquely named project with new volumes, loopback
ports, network and build image tags. It uses development-only synthetic credentials.
The default isolated subnet is `172.30.73.0/24`; set `VMCP_UI_TEST_SUBNET` to another
unused private CIDR if needed. Do not run concurrent live tests on the same subnet.
The test seeds a real upstream, resource/prompt selection and key through the API,
then verifies login and MCP discovery from the built UI in Chromium. It exercises
both configured data planes behind the gateway, but does not assert every request
reaches a different replica or test SSO. Screenshots are in `web/test-results-live/`.
A finally block removes its containers, network, volumes and image tags, including
on failure; existing demo data and images are not used as test state. An externally
terminated Python process may require cleaning up the printed `vmcp-ui-*` project.
Rebuild your manual demo's web image to see the new UI; running it was not changed
by these tests.


## Reproducible verification

Use the Go version in `core/go.mod`, Node 22 or newer and Docker. From a clean
checkout run `npm ci --prefix web` and `cd web && npx playwright install chromium`.
Start disposable PostgreSQL 17 and Redis 7, set `VMCP_TEST_DATABASE_URL` (a role
allowed to create/drop temporary test databases) and `VMCP_TEST_REDIS_URL`.
For full verification use Linux, build the composite fixture above and set
`VMCP_TEST_WIREMOCK_URL`, `VMCP_TEST_KAFKA_BROKERS` and
`VMCP_TEST_RABBITMQ_URL` to isolated services as in CI. Run `make verify`. Never point these variables at production infrastructure.
The release command sets `VMCP_REQUIRE_INTEGRATION=1` and
`VMCP_REQUIRE_SDK_INTEROP=1` and rejects skipped tests in the Go JSON results.
CI runs the same race, vet, frontend, browser and OpenAPI checks, plus dependency
and container scanning. `make images` builds planes and operational commands.

The pinned TypeScript MCP SDK is `@modelcontextprotocol/sdk` **1.32.1**. Its real
HTTP client negotiates **2025-06-18**, initializes, pings, lists/calls tools and
terminates a gateway session in `TestPinnedTypeScriptSDKInterop`. This does not
certify every SDK feature or claim support for newer protocol revisions. The
other integration tests cover bidirectional replay, resources/prompts and client
feature negotiation with gateway fixtures. Update the pin deliberately and
repeat compatibility tests. No March batching compatibility is advertised.
