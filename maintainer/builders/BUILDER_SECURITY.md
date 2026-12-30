# Temporary release exceptions for vmcp-builder

The local Trivy scan on 29 December 2026 reported 23 HIGH and zero CRITICAL
findings. All were under `/usr/local/lib/node_modules/npm/node_modules` in
npm CLI 12.2.3 bundled with Node 26.15.1. Changing the application's
`web/package-lock.json` does not update those dependencies.

## Dependency paths

- `npm ci → @npmcli/arborist → pacote → tar@7.5.22` extracts package archives.
  The 22 findings include resource consumption, archive metadata handling
  and symbolic link checks. This path is used during installation. Whether
  all 22 issues are reachable under the current settings is unknown.
  See the [example upstream advisory](https://github.com/isaacs/node-tar/security/advisories/GHSA-7c32-79xj-j3jp).
- `npm init → init-package-json@9.0.0 → promzard@4.0.0` is associated with
  [CVE-2026-127109](https://www.kb.cert.org/vuls/id/685399). Exposure depends
  on external control of template context field names. The current
  init-package-json call uses fixed names. Our build and test steps do not
  invoke npm init directly. Trivy reported no fixed version at review time.

## Isolated package comparisons

Two temporary npm lockfiles were scanned with the same Trivy database and
HIGH/CRITICAL filter. These comparisons did not test npm CLI compatibility.

| tar version | tar HIGH | promzard 4.0.0 HIGH |
| --- | ---: | ---: |
| 7.5.22 (builder image) | 22 | 1 |
| 7.5.24 | 21 | 1 |
| 8.2.3 | 0 | 1 |

Version 7.5.24 resolved only CVE-2026-140242. npm, pacote, libnpmdiff and
node-gyp require tar 7.x. Forcing 8.x would violate those version ranges.
Installing tar globally leaves npm's bundled copy unchanged.

## Release policy

The [exception list](builder-exceptions.json) applies only to
`barishoku/vmcp-builder` from 00:00 UTC on 30 December 2026 inclusive until
00:00 UTC on 29 January 2027 exclusive. The window cannot exceed 30 days.
Expiry blocks new releases automatically. Previously published images remain
available. The issues remain unresolved. Use trusted sources, reviewed
dependencies, isolated agents and short-lived read-only package credentials.

- Keep the original HIGH and CRITICAL report intact. Each exception must
  match the npm version, CVE, HIGH severity, package name, package version
  and file path. Unexpected findings, incomplete inventories, malformed
  reports and scanner errors block publication. Runtime and product images
  receive no exceptions.
- GitHub Actions scans the local image before registry login and scans the
  untagged candidate again by digest. Before tagging, it rechecks the decision,
  report hash, digest and expiry. Download `linux-amd64.json` for the full scan
  and `builder-decision.json` for accepted and blocked CVEs from Actions artifacts.
- The exceptions apply only to maintainer releases. Corporate scanning policies
  remain independent.

## Local verification and expiry

Run from the repository root with Docker, Python 3 and Trivy 0.76.1 installed.

```bash
set -euo pipefail
./maintainer/builders/build.sh builder
./maintainer/builders/check.sh builder
TRIVY_IMAGE_SRC=docker ./maintainer/builders/scan.sh builder \
  barishoku/vmcp-builder:local artifacts/builder-policy
python3 -m unittest discover -s maintainer/builders -p 'test_*.py'
```

Review the report when a [new npm version](https://registry.npmjs.org/npm/latest)
appears and before expiry. If a fix is available, update the version in
`Dockerfile.builder`, remove resolved CVEs and update the tests. Any renewed
acceptance of remaining risk requires explicit review. Once all findings are
resolved, remove the temporary policy and restore the standard strict scan.
Repeat the [local checks](README.md) and run Maintainer images manually.
