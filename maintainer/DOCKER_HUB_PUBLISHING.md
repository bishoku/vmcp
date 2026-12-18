# Publishing versioned Docker Hub images

The workflow `.github/workflows/docker-publish.yml` publishes application images
under the Docker Hub namespace **barishoku** when you push a version tag such as
`v1.2.0`. It first checks the main push CI evidence for the tagged commit.
No image is published unless all verification jobs succeed.

## Images

Starting with v3.1.7 all ten images temporarily target `linux/amd64` only.
`IMAGE_PLATFORMS` in `docker-publish.yml` controls Buildx, web emulation and
Trivy. To restore ARM64 in a future release, verify both architectures and set
it to `linux/amd64,linux/arm64` (see #234). Standalone Linux binary builds
continue on both architectures.

Published repositories:

- `barishoku/vmcp-web:v1.2.0`
- `barishoku/vmcp-control-plane:v1.2.0`
- `barishoku/vmcp-data-plane:v1.2.0`
- `barishoku/vmcp-migrate:v1.2.0`
- `barishoku/vmcp-omni-mcp:v1.2.0`
- `barishoku/vmcp-audit-exporter:v1.2.0`
- `barishoku/vmcp-audit-exporter-kafka:v1.2.0`
- `barishoku/vmcp-audit-exporter-rabbitmq:v1.2.0`
- `barishoku/vmcp-tenant-router:v1.2.0`
- `barishoku/vmcp-rotate-secrets:v1.2.0`

The first four serve the standard Helm installation. Enable Omni, exporters or the
router only when needed. The rotation image is an operational utility; the Helm
chart does not run rotation automatically. Test fixtures and third-party databases
or brokers are not published by this workflow.

Only the exact Git tag is pushed as an image tag. There is no `latest`, major, or
minor alias to move accidentally. Prerelease tags such as `v1.2.0-rc.1` work too.
Version components must not have leading zeroes; build-metadata suffixes containing
`+` are excluded because Docker tags do not support that character. Never move a
published Git tag. Enable Docker Hub immutable-tag rules for version tags on all ten repositories.
The workflow refuses conflicting tags. Only registry immutability closes the race
with another writer between checking and creating a tag. Deploy by digest.

## One-time Docker Hub setup

Sign in as `barishoku` and set the default repository privacy to **Public** for
this public project. Docker Hub creates missing repositories on the first push;
creating the ten repositories above manually is optional if you want to choose
their visibility individually. See [Docker Hub privacy settings](https://docs.docker.com/docker-hub/settings/).
No Docker Hub automated-build integration or GitHub account linking is required.

Create a personal access token through Docker Home → avatar → **Account settings**
→ **Personal access tokens** → **Generate new token**. Name it `vmcp-github-actions`,
choose an expiration, and select **Repo Read & Write** (or the equivalent Read &
Write label). Read-only cannot publish; delete permissions are unnecessary. Copy
the token when it is shown and keep it out of Git.
See [Docker's token creation guide](https://docs.docker.com/security/access-tokens/personal-access-tokens/)
and [permission reference](https://docs.docker.com/security/access-tokens/reference/).

For this personal namespace the workflow uses a PAT. Organization-managed OIDC
connections are a separate Docker authentication option; changing to an
organization namespace would require updating the workflow's authentication and
image references. See [Docker authentication options](https://docs.docker.com/security/access-tokens/).

## GitHub repository secret

In `bishoku/vmcp`, open **Settings → Secrets and variables → Actions → New repository
secret** and create:

- Name: `DOCKERHUB_TOKEN`
- Value: the Docker Hub personal access token you just generated.

The username is already set to `barishoku` in the workflow. You do not need a
Docker Hub password secret or a separate username secret. Rotate the token before
expiration by replacing this GitHub secret. The token is passed only to Docker's
login action, never to a Dockerfile build argument.

## Publish a version

Commit and push the workflow and application changes first. After checking the
commit you intend to publish:

```sh
git switch main
git pull --ff-only
git tag -a v1.2.0 -m "vMCP v1.2.0"
git push origin v1.2.0
```

Open **Actions → publish-docker-hub**. The tag verification summary links to the matching main push of `ci.yml` for the
exact commit. An active run is awaited; an unsuccessful run blocks publication.
Missing or incomplete evidence triggers the full CI suite. With complete successful
evidence, the tag reuses the results. Evidence at least 24 hours old (from the start
of the main run) also requires fresh npm and Go vulnerability checks. A GitHub
API error stops the gate and can be retried.

After verification, the workflow builds/pushes the ten images with a
maximum of five concurrent publishing jobs. Go binaries are
cross-compiled on the native builder; the web assets also build natively.
The workflow attaches build provenance, SBOMs and source/version labels.

After successful image publication, `publish-github-release` creates a public
GitHub Release with deployment assets. The existing `release-artifacts` workflow
also runs on version tags and uploads standalone binaries as Actions artifacts;
those binaries are not attached to the public release. Neither workflow deploys a
Kubernetes application. Pushing a version tag does publish images; ordinary pushes
to `main` only run CI/wiki workflows.

### Recovering a failed publication

```mermaid
flowchart LR
    B[Build by digest] --> I[Save ten digests]
    I --> S[Scan every published platform]
    S --> K[Sign each digest]
    K --> V[Verify registry signatures]
    V --> M[Sign images.json]
    M --> T[Check and apply version tags]
    T --> R[Verify and package GitHub release]
```

Use **Re-run failed jobs** on the original run. Keep its successful artifacts.
A full rerun can produce different index digests even for identical executable
layers. Candidates, reports and signature bundles have a requested 90-day
retention. Repository policy and the Actions rerun window can be shorter.

- **Build or scan**. Inspect the failing service. An incomplete inventory or
  a failed scan blocks signing. Resolve source or dependency defects in a new
  release. Keep existing Git tags fixed.
- **Sign**. Check OIDC and registry write access. Only signing jobs request an
  OIDC token. Per-image bundles are retained as `image-signature-*` artifacts.
- **Verify**. Public Docker Hub signature discovery may lag upload. Verification
  retries missing signatures and selected transient network errors with increasing
  delays and jitter for up to 15 minutes. Retry the failed verification job on
  the saved digest. Investigate certificate or identity mismatches immediately.
  A local bundle alone cannot pass the public registry check.
- **Promote**. All ten registry signatures and the inventory signature must
  pass first. All target tags are checked before the first write. Matching
  tags are reused. Conflicts stop the run. Docker Hub writes across repositories
  are separate, so a failure can leave a partial set. Resume with the same
  inventory. Never delete or overwrite a published version to resolve a conflict.
- **Package**. The GitHub release job checks the signed inventory again and
  verifies every registry signature. Retry that job separately if packaging
  fails. The public release is the signal that the entire set is ready.

## Use the images with Helm

After successful publication, open [GitHub Releases](https://github.com/bishoku/vmcp/releases)
and download `helm-images.yaml`, `images.json`, `images.sigstore.json`, the `vmcp-<chart-version>.tgz` chart
and `SHA256SUMS` for your version. Public release assets require no GitHub login
and do not expire like Actions artifacts. The Actions artifact
**docker-images-v1.2.0** remains available for troubleshooting.
It contains:

- `helm-images.yaml`: immutable manifest references for web, both
  planes, Omni, migrations, router and exporters.
- `images.sigstore.json`: signature bundle for the exact inventory. Follow the
  [verification guide](../docs/Release-Installation.md#verify-image-signatures).
- `images.json`: version, image repository and digest for all ten images,
  including the secret rotation utility.

Keep your existing deployment configuration and layer the image overlay last:

```sh
helm repo add bitnami https://charts.bitnami.com/bitnami --force-update
helm dependency build deploy/helm/vmcp
helm upgrade --install vmcp deploy/helm/vmcp \
  --namespace vmcp --create-namespace \
  -f my-production-values.yaml \
  -f helm-images.yaml \
  --wait --wait-for-jobs --timeout 15m
```

The overlay changes image references only: it does not enable optional exporters
or the router, create credentials, or configure external infrastructure. The chart
requires digests by default; a plain `:v1.2.0` image reference will be rejected.
Public repositories do not require image pull credentials. For private repositories,
create a Kubernetes registry pull Secret using a separate read-only token and set
`imagePullSecrets`; do not distribute the publishing token to cluster workloads.

You can also inspect the registry directly:

```sh
docker buildx imagetools inspect barishoku/vmcp-data-plane:v1.2.0
docker pull barishoku/vmcp-data-plane:v1.2.0
```

See the [Helm deployment guide](../deploy/helm/vmcp/README.md) for configuration,
TLS, database roles, stateful dependencies and upgrade ordering.

## Verification and maintenance

```sh
python3 -m unittest discover -s scripts -p 'test_prepare_image_release.py'
```

Release-manifest tests reject incomplete image sets, mixed versions, duplicate
images, unexpected repositories and malformed digests. Docker action releases are
pinned by commit; update those pins deliberately. `scripts/prepare-image-release.py`
and the workflow namespace currently target `barishoku` together: update both if
moving registries or accounts. No Docker Hub credentials are committed to this repo.

## Public GitHub Releases and existing versions

`.github/workflows/github-release.yml` runs when `publish-docker-hub` completes
successfully. It validates the source repository, workflow, tag, commit and image
inventory, then packages the exact tagged chart with its locked dependencies.
The packaged chart's `appVersion` is the application tag; its chart `version`
remains the version declared in `Chart.yaml`. Both versions are independent.

Assets are uploaded to a draft before it becomes public. Tags containing a
prerelease suffix produce GitHub prereleases. Reruns can repair an incomplete
draft, but leave an already public release unchanged. A failed release packaging
job does not rebuild or repush Docker images. Retry it after resolving the cause.
No additional token is needed: the release job uses `GITHUB_TOKEN` with
`contents: write` and `actions: read`. Release creation uses the verified existing
tag without an explicit `target_commitish`: supplying an older commit with workflow
changes can trigger a workflow-write permission check that `GITHUB_TOKEN` cannot
satisfy. See [GitHub release API permissions](https://docs.github.com/en/rest/releases/releases#create-a-release).

For manual recovery, run **publish-github-release** from main with the successful
Docker workflow run ID. It requires an unexpired signed inventory. Historical
unsigned inventories cannot be republished through this workflow.

Install directly from downloaded release assets without cloning the repository
or fetching chart dependencies separately:

```sh
sha256sum -c SHA256SUMS
helm upgrade --install vmcp ./vmcp-0.2.0.tgz \
  --namespace vmcp --create-namespace \
  -f my-production-values.yaml -f helm-images.yaml \
  --wait --wait-for-jobs --timeout 15m
```

Replace the chart archive name with the asset in your selected release. Prepare
infrastructure, Secrets, DNS, TLS and network policies using the chart guide first.
The release does not provision external infrastructure or enable optional workloads.
