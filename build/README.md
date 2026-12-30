# Building vMCP images on premises

Run `./build.sh` from the repository root to test the web application and Go
services, build ten product images, and record their local IDs. Scanning and
pushing are separate commands. The scripts run independently of GitHub Actions
and the Makefile.

Use a trusted Linux amd64 agent with Bash, standard Unix utilities, Docker
Engine, Buildx and Docker Compose v2 or later with support for `build --builder`
and `up --wait`. The builder supplies Go, Node.js, npm and Python.
The wrapper selects the default builder and expects local images to be
available to the same Docker daemon throughout the job.

## One Bamboo job

Run checkout, tests, image builds, scans and any authorized push as tasks in
one job. Use the same Docker daemon and settings throughout the job.

### Base image selection

| Input | Default reference | Used for |
| --- | --- | --- |
| `BUILDER_IMAGE` | `barishoku/vmcp-builder:v0.0.1` | Web and Go tests, compilation and packaging |
| `CORE_RUNTIME_IMAGE` | `barishoku/vmcp-runtime-core:v0.0.1` | Final layers for the nine Go services |
| `WEB_RUNTIME_IMAGE` | `barishoku/vmcp-runtime-web:v0.0.1` | Final Nginx image for the web application |

By default, tests, product builds and base scans select `v0.0.1`. Set
`BASE_IMAGE_VERSION` to select another shared version. For images built
with the maintainer script, set `BASE_IMAGE_VERSION=local`. Individual
image overrides take precedence. The ten product images use `IMAGE_TAG`
independently.

### First run on a Bamboo agent

1. Check out the full repository, including `build.sh`, `build/` (including
   `empty.conf`), `compose.test.yaml` and `compose.build.yaml`. Preserve
   executable bits and LF line endings. Run the script from the checkout root.
2. Map Bamboo variables to the exact exported names in [example.env](example.env).
   Replace the example addresses. Verify that the agent can access all three
   default references through Docker Hub or the configured mirror. For an
   offline agent, import the images first.
3. Give each attempt a unique Docker tag and a fresh output directory. Keep
   the tests, build, scan and any authorized push in the same job on the same
   daemon. A different agent cannot reconstruct images from the inventory.
4. Make the checkout, report directory and temporary scan directory visible
   at the same absolute paths on the Docker host. Check write access for
   container processes and read access for the Bamboo report collector.
5. Review the [Bamboo configuration review](BAMBOO_REVIEW.md) before enabling
   a shared agent or a registry push.

The following example assumes a Bash task with the registry paths, dependency
settings and a unique, Docker-tag-safe `BUILD_RUN_ID` exported by the plan.
`BUILD_RUN_ID` is an example input supplied by the job. Include the plan,
job, build number and retry identifier. Use a new value for every attempt.
Keep secrets outside the checkout.

```bash
set -euo pipefail
: "${BUILD_RUN_ID:?unique build attempt required}"
: "${IMAGE_PREFIX:?internal registry path required}"
export IMAGE_TAG="$BUILD_RUN_ID"
export ARTIFACT_DIR="$PWD/artifacts/$BUILD_RUN_ID"
export REPORT_DIR="$ARTIFACT_DIR/test-results"
mkdir -p "$PWD/artifacts"
mkdir "$ARTIFACT_DIR"
./build.sh list
./build.sh
./build.sh scan
```

Run `./build.sh push` only in an authorized publishing task after all required
checks pass. If publishing is enabled, append it to the same successful
script or explicitly restore the environment in a subsequent task of that
job. Never run it as unconditional cleanup. The wrapper compares the local
inventory before pushing. It does not enforce a successful test or scan.

## Commands

| Command | Behavior |
| --- | --- |
| `./build.sh` | Run web and integration tests, build all ten products, and save the inventory |
| `./build.sh list` | Print configured image names without checking local availability |
| `./build.sh test` | Run web tests followed by the integration suite |
| `./build.sh test web` | Install locked npm dependencies, check formatting, run formatter tests, lint, Vitest and API validation |
| `./build.sh test integration` | Check dependency isolation, run Go vet, SQL budgets and Go tests with the race detector against PostgreSQL 17 |
| `./build.sh test quick` | Run short Go tests, allowing skips such as database tests |
| `./build.sh images` | Build all products and save the inventory without testing |
| `./build.sh scan` | Scan all configured local product images with Trivy |
| `./build.sh scan bases` | Scan all three local base images under the strict policy |
| `./build.sh push` | Check the explicit destination, tag and local inventory, then push the configured images |

The product Dockerfile performs TypeScript checks and the production web build.
The web test task alone does not cover this step. Web tests and product builds
share the builder and npm cache. Each Go service compiles separately.
`BUILD_PARALLELISM` defaults to 3 and controls concurrent product builds.

## Coverage and isolation

PostgreSQL is the only external test service. The Go test stage does not install
npm dependencies. Web tests and builds operate on a copy of the checkout.
[core.sh](scripts/core.sh) excludes tests by exact name for Redis, Kafka,
RabbitMQ, WireMock, SDK interoperability, composites requiring compiled plugins
and operational load. Local adapter unit tests and all exporter images remain
in scope. Unexpected Go skips fail the integration run. Browser, Kubernetes,
Keycloak and release checks run outside this workflow. GitHub CI has its own
test selection.

Each test invocation creates a unique Compose project. The test database
password is only for the temporary network. No host port is published and test
containers do not mount the Docker socket. The exit trap removes the test
environment on normal exit. BuildKit caches persist. Use isolated, trusted
agents because test images contain source code.

## Reports and inventories

By default the wrapper uses `artifacts/` and `$ARTIFACT_DIR/test-results/`.
Set `REPORT_DIR` to override the latter. Collect only the current attempt's
files. Use paths relative to the checkout for Bamboo artifact and JUnit tasks.

| Path relative to the output directory | Contents |
| --- | --- |
| `images.txt` | One fully qualified image reference per line |
| `images.json` | Local Docker `image`, `id` and `size_bytes` values. Obtain registry digests separately after pushing |
| `test-results/web-test/unit.xml` | Vitest JUnit results |
| `test-results/integration/junit.xml` | Go JUnit results |
| `test-results/integration/results.jsonl` | Raw Go test events and failure details |
| `test-results/integration/sqlbudget.log` | SQL budget output |
| `test-results/scan/*.json` | Trivy reports. Exclude the `.cache` directory |

Use exit codes to decide whether a job passed. Some failures occur before
JUnit files exist. Limit access to logs and reports that may contain sensitive
data. The quick suite writes to `core-test/` instead of `integration/`.

## Registry and dependency settings

Use Bamboo-managed credentials for registry login. On a workstation, keep
a trusted Bash settings file outside the checkout and export its values.

```bash
set -a
source "$HOME/vmcp-build.env"
set +a
docker compose -f compose.test.yaml config --images
docker compose -f compose.build.yaml config --images
```

- `HUB_PREFIX` must end in `/` when set. It prefixes the three base images,
  PostgreSQL and the default Trivy image. An explicit `TRIVY_IMAGE` replaces
  the entire scanner reference. Configure `TRIVY_DB_REPOSITORY` separately.
- `IMAGE_PREFIX` must omit the trailing slash. Use the same prefix and
  `IMAGE_TAG` throughout the job. Neither registry prefix includes a URL
  scheme or credentials. `GATEWAY_VERSION` controls the version embedded in
  the gateway binaries independently of the product tag.
- `BUILDER_IMAGE`, `CORE_RUNTIME_IMAGE` and `WEB_RUNTIME_IMAGE` override
  `BASE_IMAGE_VERSION` individually. Supply references relative to `HUB_PREFIX`.
  Pin [verified digests](../maintainer/builders/README.md) for repeatable builds.
  The nine Go products use the prepared core runtime. Remove old `GCR_PREFIX`
  settings. Only the base image preparation machine needs direct GCR access.
- Set `GOPROXY` and `NPM_REGISTRY` to internal endpoints in restricted networks.
  Use a single internal Go proxy without a public fallback. Keep checksum
  verification enabled and arrange access to the checksum service through
  the proxy. The Docker host, builder and scanner each need appropriate CA
  trust. Keep TLS verification enabled.

### Temporary credentials

Keep tokens out of URLs, build arguments and the repository. Provide absolute
paths through `NPMRC_FILE` and `NETRC_FILE`. Use temporary files with mode
0600 outside the checkout. BuildKit mounts these only during the relevant
build steps. Changing a secret alone does not invalidate cached steps.
For a credential check, rebuild the relevant Compose target with `--no-cache`
and account for persisted dependency caches.

Scope npm credentials to the registry path. Have the secret manager replace
the placeholders in these examples.

```text
//packages.example.org/artifactory/api/npm/npm-virtual/:_authToken=TOKEN
```

For Go module access, the corresponding netrc entry can look like this.

```text
machine packages.example.org login USER password TOKEN
```

## Agents without internet access

Mirror the published images or transfer trusted archives outside the checkout.
Keep the configured image names consistent with the mirror. The following
example assumes that the three release images are already present on the
connected host.

```bash
docker image save -o /tmp/vmcp-bases.tar barishoku/vmcp-builder:v0.0.1 barishoku/vmcp-runtime-core:v0.0.1 barishoku/vmcp-runtime-web:v0.0.1
# Transfer the archive over a trusted channel, then run on the agent
docker image load -i /tmp/vmcp-bases.tar
```

If using `HUB_PREFIX` with locally imported tags, add matching names.

```bash
for name in builder runtime-core runtime-web; do
  docker tag "barishoku/vmcp-${name}:v0.0.1" "${HUB_PREFIX}barishoku/vmcp-${name}:v0.0.1"
done
```

An archive of the base images alone is insufficient. Provide PostgreSQL 17,
the scanner and its database, and working internal Go and npm services.
Strict base scanning reports the builder's [known HIGH findings](../maintainer/builders/BUILDER_SECURITY.md).
The maintainer exception policy is separate from the on-prem scan.

## Direct Compose builds

The following alternative builds products without running the wrapper's
tests or creating its inventory. Use a separate publication process if you
choose this path.

```bash
export IMAGE_TAG=portable-check
docker compose -f compose.build.yaml config --images
docker compose --parallel 3 -f compose.build.yaml build --builder default
./build.sh scan
```

Append a service name such as `control-plane` to the build command for a
single service. The scan still expects every image. Trivy reads temporary
Docker archives and returns failure for HIGH or CRITICAL findings or scanner
errors. If your organization uses its own scanner, enforce its result in the
publishing job.
