#!/usr/bin/env bash
# Check a local image or the exact registry candidate, without network access.
set -euo pipefail
name=${1:?expected image name}
image=${2:-barishoku/vmcp-$name:local}
inspect() { docker image inspect --format "$1" "$image"; }
[[ $(inspect '{{.Os}}/{{.Architecture}}') == linux/amd64 ]]
case "$name" in
  builder)
    docker run --rm --network none "$image" sh -ec '
      go version; node --version; npm --version; git --version; python3 --version
      mkdir /tmp/check && cd /tmp/check
      printf "package check\nimport \"testing\"\nfunc TestRace(t *testing.T) {}\n" > check_test.go
      go test -race check_test.go
    ' ;;
  runtime-core)
    root=$(cd "$(dirname "$0")/../.." && pwd)
    upstream=$(grep '^FROM gcr.io/distroless/' "$root/core/Dockerfile")
    grep -Fxq "$upstream" "$root/maintainer/builders/Dockerfile.runtime-core" || {
      echo "Distroless base differs from core/Dockerfile" >&2
      exit 1
    }
    [[ $(inspect '{{.Config.User}}') == nonroot:nonroot ]]
    # Distroless has no shell. Inspect the stopped container directly.
    tmp=$(mktemp -d)
    trap 'if [[ -n ${cid:-} ]]; then docker rm "$cid" >/dev/null; fi; rm -rf "$tmp"' EXIT
    cid=$(docker create --network none "$image" /app)
    docker cp "$cid:/etc/passwd" "$tmp/passwd"
    docker cp -L "$cid:/etc/ssl/certs/ca-certificates.crt" "$tmp/ca.crt"
    grep -q '^nonroot:[^:]*:65532:65532:' "$tmp/passwd"
    grep -q 'BEGIN CERTIFICATE' "$tmp/ca.crt" ;;
  runtime-web)
    [[ $(inspect '{{.Config.User}}') == 65532:65532 ]]
    docker run --rm --network none "$image" nginx -t ;;
  *) echo "Unknown base image" >&2; exit 2 ;;
esac
