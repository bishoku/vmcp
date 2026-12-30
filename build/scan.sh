#!/usr/bin/env bash
# Scan local image archives without exposing the Docker socket to Trivy.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${REPORT_DIR:-"$PWD/artifacts/portable"}/scan
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
case "${1:-products}" in
  products) docker compose -f compose.build.yaml config --images > "$tmp/images" ;;
  bases)
    version=${BASE_IMAGE_VERSION:-v0.0.1}
    printf '%s\n' "${HUB_PREFIX:-}${BUILDER_IMAGE:-barishoku/vmcp-builder:${version}}" \
      "${HUB_PREFIX:-}${CORE_RUNTIME_IMAGE:-barishoku/vmcp-runtime-core:${version}}" \
      "${HUB_PREFIX:-}${WEB_RUNTIME_IMAGE:-barishoku/vmcp-runtime-web:${version}}" > "$tmp/images" ;;
  *) echo "Usage: $0 [products|bases]" >&2; exit 2 ;;
esac
test -s "$tmp/images"
options=()
if [[ -n ${TRIVY_DB_REPOSITORY:-} ]]; then
  options+=(--db-repository "$TRIVY_DB_REPOSITORY")
fi
failed=0
while read -r image; do
  name=${image##*/}
  name=${name//:/-}
  echo "Scanning $image"
  docker image save -o "$tmp/image.tar" "$image"
  if ! docker run --rm --user "$(id -u):$(id -g)" \
      -v "$tmp:/input:ro" \
      -v "$(cd "$out" && pwd):/reports" \
      "${TRIVY_IMAGE:-${HUB_PREFIX:-}aquasec/trivy:0.76.1}" image \
      --cache-dir /reports/.cache "${options[@]}" --input /input/image.tar \
      --skip-version-check --scanners vuln --severity HIGH,CRITICAL --exit-code 1 --timeout 10m \
      --format json --output "/reports/$name.json"; then
    failed=1
  fi
  test -s "$out/$name.json" || failed=1
done < "$tmp/images"
exit "$failed"
