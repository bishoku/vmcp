# Bamboo readiness review

Static review of the Compose files, Dockerfiles, ignore files, shell wrappers,
test scripts and sample environment. The checkout contains no Bamboo plan or
Specs file for this workflow. Agent topology, task mappings, permissions and
Artifactory settings remain unverified. These findings describe the current
files. The base version now defaults to `v0.0.1`. The remaining controls below depend on the plan or further changes.

## Before the first clean checkout

The plan uses one Bamboo job for checkout, tests, product builds, scans and
any authorized push. Keep all tasks on the same Docker daemon. A retry is
a new attempt and must use its own output directory and product tag.

Select a revision containing `build.sh`, `build/`, `compose.test.yaml` and
`compose.build.yaml`. The original `base-v0.0.1` Git tag contains only the
maintainer tooling for this workflow. Preserve executable modes and include
`build/empty.conf` in the checkout.

## High priority

| Finding and evidence | Bamboo impact | Recommended control |
| --- | --- | --- |
| The Dockerfiles and base scanner default to `v0.0.1`. [example.env](example.env#L6) includes a sample product tag. | An incomplete mirror can still block a clean build. Reusing the sample tag can overwrite an earlier build. | Mirror all three release images or pin verified digests. Use a unique product tag per attempt. |
| [build.sh](../build.sh#L40) shares the default output directory. [compose.build.yaml](../compose.build.yaml#L14) uses explicit image names. Only [test projects](verify.sh#L12) receive random names. | Two builds on one daemon can replace the same product tags, even with different Compose project names. Reused directories can mix inventories and reports. | Allocate a fresh absolute directory and unique tag for every attempt. Keep the same values throughout. Never share a Docker daemon between untrusted builds and release jobs. |
| [scan.sh](scan.sh#L10) resolves names from Compose. [push](../build.sh#L66) compares local IDs with the inventory but does not read scan results. [images](../build.sh#L54) can create that inventory without tests. | A separate push task can succeed after a skipped scan. A tag replaced during a scan can point back to the original image by push time. A passing inventory check alone cannot prove which content was scanned. | Gate publication on the test and scan exit codes. Bind scan evidence to the exact image content and build revision. Restrict write credentials to approved runs. Verify registry digests after push and handle partial pushes explicitly. |
| [Test reports](../compose.test.yaml#L21) and [scanner input and output](scan.sh#L28) use host bind mounts. Both [build](../build.sh#L60) and [test](verify.sh#L21) select `--builder default`. | A containerized agent using a host socket or a remote daemon may see different paths. The scanner may not find the archive, or Bamboo may never see the reports. | Keep all steps on one daemon. Verify identical host paths for the checkout, `REPORT_DIR` and `TMPDIR`. Otherwise introduce an explicit image and report transfer step. |
| [build.sh](../build.sh#L67) reads shell variables. [scan.sh](scan.sh#L13) also reads base references directly from the shell. Compose can resolve values independently from a checkout `.env` file. | A Compose-only setting can build the intended images while the scanner selects other bases or push rejects a missing variable. Values exported in one script need not reach the next task. | Inject the same explicit environment into each task or use one Bash script. Validate nonempty values and reject unexpected registry destinations. Avoid sourcing untrusted files. |

## Restricted networks and agent lifecycle

- **Dependency access.** [Dockerfile.test](Dockerfile.test#L19) supplies
  `GOPROXY` as a build argument and mounts netrc only for module download.
  [core.sh](scripts/core.sh#L4) runs Go commands in a separate container.
  A missing dependency at runtime has no corresponding proxy or credential
  mapping in [compose.test.yaml](../compose.test.yaml#L27). Verify that all
  dependencies are staged. Consider blocking runtime downloads explicitly.
  Check internal mirrors with cold caches, including checksum access.
- **Scanner access.** [scan.sh](scan.sh#L19) supports an alternate DB address,
  but its container receives no explicit private CA, proxy or registry
  credentials. An authenticated Docker pull of the scanner does not establish
  access to the database inside it. Arrange trusted read-only DB access.
  The default cache lives under the report directory. A fresh directory per
  run means a fresh download unless a separate cache strategy is provided.
- **Artifact collection.** [core.sh](scripts/core.sh#L18) registers its JUnit
  trap after vet and SQL checks. [web.sh](scripts/web.sh#L6) produces XML
  during Vitest, before API validation. A failure can leave missing, incomplete
  or stale reports. Collect only this attempt's files, preserve exit codes,
  and retain failure logs even if JUnit parsing fails. Check file ownership
  and cleanup permissions on bind mounts.
- **Build context.** [Dockerfile.core](Dockerfile.core#L10) copies the core
  directory. [Its ignore file](Dockerfile.core.dockerignore) uses root-level
  patterns for several key and certificate extensions, unlike the recursive
  patterns in the test and web contexts. Keep temporary credentials and
  generated certificates outside all build contexts. Review nested paths and
  restrict cache access before sharing agents.
- **Cancellation and capacity.** [verify.sh](verify.sh#L17) uses an exit trap.
  A killed agent may leave a database, network, test images or volumes behind.
  [scan.sh](scan.sh#L7) also uses temporary disk space. Budget for nine Go
  builds, npm, the race detector, ten output images, archives and cache growth.
  Limit parallelism and clean up only resources belonging to the failed job.
- **Policy differences.** [scan.sh](scan.sh#L34) uses strict HIGH and CRITICAL
  filtering for bases and products. The published builder has known HIGH
  findings. A mandatory `scan bases` step will fail with those findings.
  Agree on the corporate policy before adoption. Keep the runtime and product
  gates strict.

## Checks for the plan owner

Confirm how Bamboo maps variables, handles retries, assigns agents and collects
artifacts after failures. Review job permissions, proxy settings, CA trust,
mirror paths and registry write scope. Before enabling publication, cover a
clean agent, two simultaneous builds, a canceled run, a failed scan, and a
retry on another agent. These scenarios were not executed during this review.
