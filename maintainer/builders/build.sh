#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
case "${1:-all}" in
  all) names=(builder runtime-core runtime-web) ;;
  builder|runtime-core|runtime-web) names=("$1") ;;
  *) echo "Usage: $0 [builder|runtime-core|runtime-web|all]" >&2; exit 2 ;;
esac
for name in "${names[@]}"; do
  tag="barishoku/vmcp-$name:local"
  docker buildx build --platform linux/amd64 --load -t "$tag" - < "Dockerfile.$name"
  docker image inspect --format '{{index .RepoTags 0}} {{.Size}} bytes' "$tag"
done
