# vMCP Helm chart

Both planes inherit `runtime.auditMode` (default `relax`) unless a stored audit
policy selects a mode. Relax can lose queued records, including administrative
changes. Select `strict` for durable admission. To isolate data-plane journal
connections within the existing pool budget, set `dataPlane.env.VMCP_DB_AUDIT_CONNS`
to the string `"1"` or `"2"`. Leave at least two general connections.

> **V3 requires a separate empty database.** Upgrade procedures do not cross
> the v2 to v3 boundary. Preserve v2 data, volumes and keys separately.
> Follow the [v3 installation instructions](../../../docs/Deployment.md#v3-installation-boundary).

The chart deploys HTTP MCP API planes, the management UI, optional independent
audit exporters, and an optional dedicated-tenant router. It supports external
infrastructure and pinned optional PostgreSQL, Redis, Kafka and RabbitMQ subcharts.
Kubernetes 1.27+ and Helm 3.17+ are required. CI exercises Kubernetes 1.32.

Install versioned application images using the [release installation guide](../../../docs/Release-Installation.md).
Published versions are available as [GitHub Releases](https://github.com/bishoku/vmcp/releases)
with a digest-pinned `helm-images.yaml` overlay, an image inventory, checksums and
a packaged chart including locked optional dependencies. Download the archive and
install it with your production values followed by the image overlay; dependency
downloads are unnecessary when using the packaged release chart.

## Trial stack in one command

From the repository root, run:

```sh
./deploy/helm/vmcp/quickstart.sh --context YOUR_CONTEXT --version v0.0.2
```

The script provisions trial infrastructure, stable Secrets and database roles,
runs migrations and installs vMCP. Use `--help` for broker/exporter, monitoring,
ingress, storage and cleanup options. Add `--omni --version v1.2.4` to install
Omni MCP with keyword discovery; no embedding or reranker model is required.
`--mock` adds a create-only Meridian Bank playground (20 mock banking upstreams,
40 virtual servers, 30 teams, 40 projects); `--keycloak` adds trial SSO with 107
team users and group mappings (with ingress, also supply `--keycloak-host`).
For a fresh install behind an external TLS proxy, add `--external-https` to
generate HTTPS public URLs and Keycloak client settings without ingress TLS.
Use `--tls-secret` instead when TLS terminates at the Kubernetes ingress.
`./deploy/helm/vmcp/demo.sh` lists users, teams and servers and prints the demo
credentials. See the [full quickstart guide](../../../docs/HELM_QUICKSTART.md).
Add `--dry-run --output-dir /tmp/vmcp-preview` to inspect fresh-install manifests
without Kubernetes access. The output includes placeholder Secrets and bootstrap
SQL; it is a review preview, not a directly applicable installation bundle.
This configuration is for isolated trials; production installation follows below.

## Installation with external infrastructure

Use `examples/production.yaml` as a starting point. Its domains, addresses and
image digests are placeholders, not runnable production credentials.

1. Publish separate images built with `core/Dockerfile` and `SERVICE=control-plane`,
   `data-plane`, `migrate`, and any enabled exporter. Build `web/Dockerfile` for the UI.
   Configure complete image references including `@sha256:...`. Supply registry
   access through `imagePullSecrets`. Production digest enforcement is on by default.
2. Provision PostgreSQL and Redis, database LOGIN roles and Secrets described below.
3. Set real public hosts, ingress TLS, network destinations and trusted proxy CIDRs.
4. Restore the locked dependencies and install:

```sh
helm repo add bitnami https://charts.bitnami.com/bitnami --force-update
helm dependency build deploy/helm/vmcp
helm lint deploy/helm/vmcp -f my-production-values.yaml
helm upgrade --install vmcp deploy/helm/vmcp \
  --namespace vmcp --create-namespace \
  -f my-production-values.yaml \
  --wait --wait-for-jobs --timeout 15m
```

The defaults do not contain application images, encryption keys or database
credentials. Missing required values fail rendering. Keep production credentials
out of Git and shell command arguments.

## Configuration and Secrets

`values.yaml` is the configuration reference; `values.schema.json` validates
supported shapes. `runtime` provides structured pool, audit, OIDC, agent JWT,
egress and public-endpoint settings. `controlPlane`, `dataPlane`, `web`,
`exporters.http`, `exporters.kafka`, and `exporters.rabbitmq` have independent
workload configuration. `workloadDefaults` supplies shared defaults.

Secret sources support either an existing Secret or a chart-created value:

```yaml
credentials:
  masterKey:
    existingSecret: vmcp-encryption
    key: master-key
  adminToken:
    existingSecret: vmcp-admin
    key: token
database:
  controlPlane:
    existingSecret: vmcp-database
    key: control-plane-url
```

Alternatively set `existingSecret: ""` and `value: ...` in a private values file.
The chart creates a deterministically named Secret. It never generates or rotates
credentials on upgrade. Master keys must decode to 32 bytes. Existing Secret
contents are validated by the application, not read during chart rendering.
Inline Secret values may use Helm templates, for example
`postgres://user:password@{{ .Release.Name }}-postgresql:5432/vmcp?sslmode=verify-full`.
Use URL-encoded credentials in connection URLs. Template expansion is for trusted
operator-owned values only.

Full database URLs preserve pgx TLS/connection options and avoid reconstructing
credentials from Kubernetes Secret contents. Separate `database.controlPlane`,
`database.dataPlane`, `database.migration`, optional `database.listener`, and each
exporter's `database` source support independent roles. Provision and review SQL
grants before startup; the chart does not assume one account can safely serve all
roles. Use the audit role examples in `deploy/postgres/audit-roles.sql` after
migration. Control-plane retention currently runs in the control-plane process,
so its database privileges must account for the configured retention policy.

Use `sslmode=verify-full` and mount PostgreSQL CA/client certificates when needed.
Set `database.listener` to a direct/session-pooled PostgreSQL endpoint when normal
traffic uses transaction pooling. Migration credentials need DDL ownership and
a direct/session-pooled endpoint for the advisory lock. Budget all pools,
listeners, exporter connections, migrations, monitoring and administrative reserve.

`rateLimit.enabled` enables shared Redis counters and requires a `redisURL` source.
The default failure policy is `strict`; `rediss://` URLs configure TLS. Enabling
the Redis subchart and enabling shared quotas are separate choices.

Each component also accepts:

- `env` for non-secret application environment variables, including OTel settings.
- `secretEnv` mapping variable names to the same Secret source structure.
- `envFrom` for operator-managed bulk environment sources.
- `extraVolumes` and `extraVolumeMounts` for CA files, mTLS keys and other settings.

Explicit chart-managed variables cannot be overridden through `env`/`secretEnv`.
Use structured runtime settings for the variables they manage. Existing Secrets from External
Secrets Operator, Sealed Secrets, or another operator work without installing that
operator as part of vMCP. Inline Secret changes trigger a rollout; existing Secret
changes need your reloader or an explicit `kubectl rollout restart`.
`extraSecrets` can create operator-named Secrets with `{name, data}` entries,
including multi-key credentials needed by optional subcharts. Names must be unique
within the namespace. Helm stores inline values and Secrets in release history;
Kubernetes Secrets are not inherently encrypted at rest. Use cluster encryption,
RBAC and an external secret manager where required.

## Workloads and web runtime

Planes and UI default to two replicas, zero-unavailable rolling updates, PDBs,
CPU/memory requests and limits, and preferred node spreading. Configure stricter
zone/node placement with `affinity` or `topologySpreadConstraints` when cluster
capacity permits it. Every component supports resources, scheduling, annotations,
service-account identity, bounded temporary storage, probes and optional HPA.
HPA requires the metrics API and CPU requests. Size database connections against
HPA maximums. Prefer concurrency/load-derived scaling for long-lived MCP streams;
CPU alone may not represent demand.

Containers run without root, privilege escalation, added capabilities or service
account tokens, with read-only root filesystems and RuntimeDefault seccomp. The
105-second default termination grace must be at least 15 seconds longer than
`runtime.drainTimeout`. Startup/readiness checks gate API service traffic on the
schema and actual dependency health. Dependency outages should not trigger
liveness restart loops. Exporters have no HTTP health endpoint: the chart does
not attach misleading HTTP probes to them. Monitor their logs and durable receipt
state; Pod readiness alone does not prove successful SIEM delivery.

The web image listens on unprivileged port 8080. `VMCP_CONTROL_PLANE_URL` configures
its nginx proxy at startup; Helm supplies the release-specific Service address.
The UI loads public gateway configuration from `/runtime-config.js`, provided by a
ConfigMap with `Cache-Control: no-store`. One web image works across environments.
This file must contain only public settings. The existing Vite build-time option
remains a fallback for development.

## Migration and upgrade lifecycle

On first installation, migration is an ordinary revision-named Job, so its
Secrets, ServiceAccount and optional PostgreSQL can be created by the same
release. Planes reject an old schema and may restart until migration completes.
Use `--wait --wait-for-jobs` and a timeout covering dependency startup and retries.
The Job has a 10-minute deadline, bounded retries and one-day cleanup TTL.

On upgrade, migration is a blocking `pre-upgrade` hook, before application rollout.
It uses the **already provisioned** migration Secrets, ServiceAccount, certificate
volumes, network policies and database endpoint. Stage changes to those resources
before an upgrade that needs them, or use externally managed Secrets/resources.
An upgrade cannot bootstrap a newly added database dependency before its hook;
provision it separately first. A newly enabled migration ServiceAccount likewise
must exist before the hook runs. This is an explicit Helm lifecycle constraint.

Set `migration.mode: manual` to omit the Job and run migrations in your deployment
pipeline before updating workloads. This supports GitOps controllers whose hook
semantics differ from Helm CLI. `migration.enabled: false` also omits its Secrets
and ServiceAccount. Plane startup schema validation always remains enabled.

Migrations serialize with an advisory lock. A failed upgrade must be investigated;
Helm `--atomic` rollback does not reverse committed DDL. Review compatibility with
old pods before every schema change, back up first, and use additive/expand-contract
migrations for rolling upgrades. Retain keys and tenant identity across restore.
Do not change `tenantId` against an existing database.

## Ingress and network isolation

The optional Ingress serves the console host through web/nginx (`/api` and `/auth`
proxy to control plane), and the gateway host only under `/mcp/` and
`/.well-known/oauth-protected-resource`. It does not expose `/metrics`, `/readyz`,
`/healthz` or `/audit-status` publicly. Configure your ingress class, TLS Secret,
SSE read/send timeouts and disabled response buffering. The supplied example uses
nginx annotations; use equivalent settings for your chosen controller.

Component-specific NetworkPolicies default to DNS-only outbound access, except
web-to-control-plane proxy traffic. They do not accidentally select dependency
pods by a shared release label. Configure ingress/monitoring source selectors and
explicit dependency/IdP/upstream/SIEM/OTLP egress peers and ports. Subcharts have
their own network policy settings, which must also allow vMCP clients. Policies
require a supporting CNI. DNS policy assumes kube-system DNS; adapt selectors for
NodeLocal DNS or your cluster architecture. NetworkPolicy filters pods/ports, not
HTTP paths; monitoring peers can reach other API paths on the same port, where
normal application authentication still applies. vMCP's own SSRF egress policy is
a separate required layer for private upstream endpoints.

## Optional bundled dependencies

Overlay `examples/bundled.yaml` to see all four dependency configuration blocks.
It is a template, not runnable HA infrastructure. Set only the dependencies you
actually need. Enabling Kafka/RabbitMQ does not enable an audit exporter, and
selecting an external destination does not require a bundled broker.

Chart versions are pinned in `Chart.yaml`/`Chart.lock`. The pins match PostgreSQL
17, Redis 8, Kafka 4.0 and RabbitMQ 4.1 chart interfaces. Review compatibility and
update deliberately. Bitnami's public image catalog changed in 2025; historical
public version tags can be unavailable or unmaintained. Enabled dependencies
therefore require explicit image digests and stable credential Secret references.
Supply maintained, compatible Bitnami Secure Images or reviewed private mirrors;
do not substitute stock upstream images into Bitnami charts without testing their
entrypoints, paths and environment contracts. Configure all auxiliary images too
if enabling exporters, volume permission jobs or other subchart features.

The bundled example uses placeholder private images and explicitly disables
Bitnami's registry-name verification to demonstrate a reviewed private mirror.
That switch does not establish image compatibility or security. Actual images,
registry access, TLS and dependency installation must be verified in your environment.

Subchart credential Secrets are separate from vMCP connection-URL Secrets. Configure
matching DNS, users, passwords, TLS trust and database name in both. By default a
Service is generally named `<release>-postgresql`, `<release>-redis-master`,
`<release>-kafka`, or `<release>-rabbitmq`; check the rendered output when overriding
names or architecture. The PostgreSQL subchart's single application user is not a
least-privilege role provisioning system: use reviewed initialization SQL or a
separate database provisioning process for production identities.

Use `postgresql.primary.persistence`, `redis.master.persistence`,
`kafka.controller.persistence`, `rabbitmq.persistence`, their storage classes,
resources, placement and TLS/auth options. Single-instance PostgreSQL or Redis is
not HA. Three broker replicas alone do not prove broker durability, quorum queue
setup or failure tolerance. Operate backups/PITR, replication, failover fencing,
PVC lifecycle, topology and recovery drills separately. Avoid automatic stateful
service version upgrades alongside an application upgrade. Removing a dependency
or uninstalling the release does not safely decommission its data: review the
subchart's PVC retention and Secret recovery behavior first.

## Audit destinations and monitoring

Overlay `examples/exporters.yaml` for independent HTTPS, Kafka and RabbitMQ
Deployments. Supply the matching exporter binary image, restricted database LOGIN,
destination configuration and TLS/authentication. Different destinations must use
different stable consumer names; the chart does not enforce uniqueness. Kafka
brokers discovered through metadata must be reachable under both Kubernetes and
application egress policy. Provision Kafka topics and RabbitMQ exchanges/queues
and durable bindings before starting exporters. At-least-once delivery requires
receiver deduplication by event UUID. See `docs/AUDIT_EXPORTERS.md` for all settings.

Overlay `examples/monitoring.yaml` for two ServiceMonitors, the existing alert groups,
and both existing Grafana dashboards. ServiceMonitor/PrometheusRule creation fails
clearly unless their CRDs exist. This chart does not install Prometheus Operator
or Grafana. Configure their label/namespace selectors, scrape access and dashboard
sidecar label. Optional `monitoring.dashboards.namespace` targets an existing
Grafana namespace. Adjust authorization-staleness alerts when changing the runtime
staleness budget. Resources contain the repository's existing monitoring assets;
CI checks that copies do not drift.

The optional tenant router requires its own image, operator-owned directory in
`env.VMCP_TENANT_DIRECTORY`, mounted server certificate/key and corresponding
`VMCP_TENANT_CERT`/`VMCP_TENANT_KEY` paths. It listens with TLS on port 8443 and is
not exposed by the standard console/gateway Ingress. Configure a separate routing
entry point, network permissions and probes. See `docs/TENANT_OPERATIONS.md`.

## Verification and operational limits

```sh
helm repo add bitnami https://charts.bitnami.com/bitnami --force-update
helm dependency build deploy/helm/vmcp
HELM_BIN=helm node --test tests/helm/chart.test.cjs
```

The test suite covers install/upgrade/manual migration rendering, secret stability,
credential isolation, HPA/PDB behavior, networking, CRD checks, monitoring asset
parity, optional dependencies and rejected configurations. CI also builds images
and runs `tests/helm/smoke.py` in a disposable Kind cluster: fresh install, runtime
web configuration, authenticated MCP tool execution, upgrade and rolling restart.
The smoke test explicitly uses local non-production credentials, plaintext test
services and disabled NetworkPolicy; Kind's default CNI does not establish policy
isolation. Optional stateful subcharts are rendered/schema-validated, not certified
for live HA. No chart can establish production RPO/RTO, load capacity or compliance
without evidence from the intended infrastructure.

## Optional Omni MCP

Since chart 2.1.3, configure model-provider egress independently:

```yaml
omni:
  egressAllowCIDRs: ["10.152.183.135/32"] # Example: replace with your model Service IP.
  egressAllowHosts: ["omni-models.omni-models.svc.cluster.local"]
```

These values set `VMCP_EGRESS_ALLOW_CIDRS` and `VMCP_EGRESS_ALLOW_HOSTS`
only on Omni. They default to empty lists and never inherit or extend
`runtime.egressAllowCIDRs` / `runtime.egressAllowHosts`, which continue to
control CP/DP. Private destinations require an explicit CIDR even when the host
is allowed. A nonempty host list restricts destinations to those exact names;
include both embedding and rerank hosts when they differ. Prefer narrow Service
IP grants; update them if a Service is recreated with a different IP. Kubernetes
NetworkPolicy is separate and must also allow the destination and port when enabled.

Chart 2.1.3 reuses the signed application v2.1.2 images. Download its packaged
chart and unchanged image overlay from the `helm-v2.1.3` GitHub release. Upgrade
with `--reuse-values -f omni-egress.yaml -f helm-images.yaml` and wait for rollout.
No new application image or database migration is introduced. Existing Helm
migration hooks still run in automatic mode. Keep the Omni grants in your own
values file; direct `kubectl set env` changes are not a persistent Helm configuration.


The v1.2.0 image inventory includes `omni-mcp`, but `omni.enabled` defaults to false.
Set `omni.enabled: true`, supply `omni.secret` through an existing Secret (same
secret is wired to CP/DP/Omni), and optionally set `omni.embeddingURL`,
`omni.embeddingModel` and `omni.embeddingKey`. For self-signed embedding HTTPS
endpoints, `omni.embeddingInsecureSkipVerify: true` sets
`VMCP_OMNI_EMBEDDING_INSECURE_SKIP_VERIFY=true` on Omni only (default `false`).
It disables certificate-chain and hostname verification; TLS encryption remains.
This option requires Omni v1.2.1 or later; v1.2.0 ignores the flag. `omni.publicURL` defaults to
`runtime.publicGatewayURL`; public ingress uses the existing gateway host.
Only the exact Omni MCP and OAuth metadata paths are routed publicly.

```yaml
omni:
  enabled: true
  secret:
    existingSecret: vmcp-omni-bridge
    key: secret
  refreshInterval: 30s
  # Optional; otherwise discovery explicitly uses keyword mode.
  embeddingURL: https://embeddings.example.com/v1/embeddings
  embeddingModel: your-approved-model
  embeddingKey:
    existingSecret: vmcp-embeddings
    key: api-key
```

Create the bridge secret with at least 32 random characters. Apply the release's
`helm-images.yaml` last to set the signed digest-pinned Omni image along with the
other components. Size `omni.resources` independently of the data plane; no DB
credentials are mounted into Omni. Existing vMCPs remain unpublished after
migration 34. Enable publication in the editor and retain existing runtime grants.
See [Omni MCP](../../../docs/Omni-MCP.md) for behavior and
[non-Helm setup](../../../docs/Omni-MCP-Installation.md) for the environment reference.

Anonymous Omni access is opt-in: `omni.allowAnonymous: true` sets
`VMCP_OMNI_ALLOW_ANONYMOUS=true` on DP and Omni. Only published vMCPs that allow
anonymous runtime access become public. Defaults remain false; requires images
v1.2.2 or later. See the
[anonymous access guide](../../../docs/Omni-MCP-Installation.md#anonymous-published-servers).

Embedding providers may be keyless: leave both `omni.embeddingKey.existingSecret`
and `omni.embeddingKey.value` empty to omit the provider Authorization header.
See [model requirements and keyless Helm examples](../../../docs/Omni-MCP-Embedding.md)
for vector dimensions (1–4,096), API contract, batch/timeouts and model replacement.

The discovery-quality update additionally supports `omni.embeddingDimensions`
(0 learns; 1–4096 asserts, never resizes), `omni.embeddingRevision`,
`omni.embeddingQueryPrefix`, `omni.embeddingDocumentPrefix`, and optional
`omni.minSimilarity` (0 disables). `omni.embeddingTextFormat` defaults to
`legacy-v1`; `tool-first-v1` is an opt-in evaluated representation. Configure prefixes only as required by the
model and preserve trailing spaces. Calibrate a similarity floor rather than
assuming a universal confidence threshold. See the embedding guide for rebuild,
coverage and fallback semantics; these options require v1.2.2 or later.

Optional `omni.rerank` configures a separate URL/model/key, timeout, candidate pool,
score floor, failure policy and TLS verification switch. It defaults to disabled
(empty URL). Provider keys may be empty for keyless on-prem services. For strict
no-match behavior during outages choose `failurePolicy: closed`; fallback returns
retrieval results with an explicit fallback search mode. See
[rerank configuration/calibration](../../../docs/Omni-MCP-Reranking.md). Requires
v1.2.2 or later.

## Invocation security protocol lab

Run `./deploy/helm/vmcp/quickstart.sh --security-demo` from a source checkout for an isolated Docker Compose lab with Keycloak OTP, an approval service and a browser MCP client supporting both OAuth-user and shared-application/caller-context identity modes. See [Invocation security](../../../docs/Invocation-Security.md) for setup and scenarios. This option does not modify a Helm installation.

## Composite REST in v3

Execution defaults to disabled. For reviewed packages overlay
`examples/composite.yaml` on production values. Budget WASM linear memory
per replica with `runtime.composite.memoryMiB` and set the default warm
target with `runtime.composite.minIdle`. Allow extra container memory for
compiled modules, Go and normal gateway traffic. Check each replica after
rollout. See [gateway operation](../../../docs/composite-embedded.md).

### Managed outbound certificates

Set `managedCertificates.enabled: true`. Each control-plane, data-plane and Omni pod runs its own image with command `/prepare-certs` before starting the service. The initializer defaults to the control-plane database Secret; set `managedCertificates.database.existingSecret` and `key` to override it. Include PostgreSQL in the permitted egress of these pods. Existing workload `env.SSL_CERT_DIR` paths are retained.

For plain Kubernetes manifests apply the same pod settings to each of the three Deployments. Use the existing service image (including its digest) in place of SERVICE_IMAGE. The volume must be writable by the non-root initializer (for example, pod fsGroup 65532).

```yaml
# spec.template.spec
volumes:
  - name: managed-certificates
    emptyDir: {}
initContainers:
  - name: prepare-certs
    image: SERVICE_IMAGE
    command: ["/prepare-certs"]
    env:
      - name: VMCP_DATABASE_URL
        valueFrom:
          secretKeyRef: {name: vmcp-database, key: control-plane-url}
    volumeMounts:
      - {name: managed-certificates, mountPath: /etc/vmcp/managed-certs}
```

Add a read-only mount of the same volume at the same path to the service container. Set `SSL_CERT_DIR=/etc/ssl/certs:/etc/vmcp/managed-certs`, retaining additional operator CA directories, and set `VMCP_MANAGED_CERTIFICATES_ENABLED=true` on the control-plane. Recreate pods to apply saved changes.
