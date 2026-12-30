# Preparing and releasing base images

Run these commands from the repository root on an internet-connected machine
with Docker Buildx, Python 3 and Trivy 0.76.1.

```bash
set -euo pipefail
./maintainer/builders/build.sh
for name in builder runtime-core runtime-web; do
  ./maintainer/builders/check.sh "$name"
  TRIVY_IMAGE_SRC=docker ./maintainer/builders/scan.sh "$name" \
    "barishoku/vmcp-${name}:local" "artifacts/base-check/$name"
done
```

The script builds three Linux amd64 images from empty build contexts and loads
them into local Docker. To build one image, run for example
`./maintainer/builders/build.sh runtime-core`. These commands do not push
images. The builder scan applies the [temporary security exceptions](BUILDER_SECURITY.md).

- `barishoku/vmcp-builder:local` includes Alpine, Go, Node.js, npm, Bash,
  Python, Git, GCC and musl development files.
- `barishoku/vmcp-runtime-core:local` supplies the Distroless base for nine
  Go services without an extra filesystem layer. On-prem builds do not need
  a GCR mirror. The check script compares the upstream digest with
  `core/Dockerfile`.
- `barishoku/vmcp-runtime-web:local` includes upgraded Alpine packages and
  a non-root Nginx configuration. The product build adds the template and
  compiled application. Review Nginx and package updates alongside `web/Dockerfile`.

## Shared Docker Hub releases

[Maintainer images](../../.github/workflows/maintainer-images.yml) releases
all three images together. The first Git tag, `base-v0.0.1`, produced
`barishoku/vmcp-builder:v0.0.1`, `barishoku/vmcp-runtime-core:v0.0.1` and
`barishoku/vmcp-runtime-web:v0.0.1`. Choose a new shared version even when
only one image changes. Product releases use their own `v*` tags. The workflow
creates neither Git tags nor a `latest` image tag.

The builder policy temporarily accepts only the 23 listed HIGH findings in
npm 12.2.3 until 00:00 UTC on 29 January 2027. State in the Docker Hub
description that the builder is for trusted builds and tests only. Link to
the [findings, scope, expiry and review procedure](BUILDER_SECURITY.md).

1. Check the [default repository visibility](https://docs.docker.com/docker-hub/settings/)
   for `barishoku`. Docker Hub can create missing repositories on first push.
   All three repositories should be public. If the default differs, provision
   them in advance. The token needs write access to the new repositories.
2. Restrict creation of `base-v*` Git tags to authorized publishers and
   prevent updates and deletions. Allow only `base-v*` tags in the
   `maintainer-images` environment and configure an approval rule.
   The repository secret `DOCKERHUB_TOKEN` needs read and write access to
   all three repositories. Delete access is unnecessary. Environment approval
   covers both publication jobs in this workflow. Other workflows can still
   access the repository secret according to their own permissions.
3. Run the workflow manually from Actions on the default branch. This builds,
   tests and scans all three images without writing to the registry. Every
   CRITICAL finding and every HIGH finding outside the exceptions blocks release.
4. After release approval, push a new `base-vMAJOR.MINOR.PATCH` tag on a
   merged commit with a successful `main` CI run. This starts publication.
   Never move an existing tag.

The `candidates` job checks that all three version tags are unused. It pushes
untagged candidates with SBOMs and provenance, tests and scans each digest,
and signs each with Cosign. Candidates are accessible by digest at this stage.
Before approving `promote`, verify public visibility on all three repositories
and check [immutable version tags](https://docs.docker.com/docker-hub/repos/manage/hub-images/immutable-tags/).
An example version pattern is `^v[0-9]+\.[0-9]+\.[0-9]+$`.

The `promote` job checks all candidate versions, commits, signatures and tag
conflicts. It revalidates the builder decision, applies the shared tag to
each image and verifies each digest.

Updates across the three repositories are not atomic. If promotion stops
partway through, retry only the failed job in the same run. It reuses the
digests in the `base-candidates` artifact, preserves matching tags and stops
on conflicts. Investigate missing artifacts or expired exceptions before
proceeding. Wait for all three verifications before consuming the release.

## Verify a published release

Run this example for the first release from the extracted `base-candidates`
directory with jq and Cosign installed. Point `repo` to the checkout and
use the exact Git tag of the release you are verifying.

```bash
set -euo pipefail
repo=/path/to/vmcp
for base in builder runtime-core runtime-web; do
  image=$(jq -er '.image + "@" + .digest' "$base/candidate.json")
  "$repo/scripts/verify-image-signature.sh" "$image" \
    'https://github.com/bishoku/vmcp/.github/workflows/maintainer-images.yml@refs/tags/base-v0.0.1'
done
```

Set `BUILDER_IMAGE`, `CORE_RUNTIME_IMAGE` and `WEB_RUNTIME_IMAGE` to their
respective verified references. Supply the corporate mirror prefix separately
through `HUB_PREFIX`. The mirror must serve the same digest. Rebuild and scan
the product images whenever the base images change.
