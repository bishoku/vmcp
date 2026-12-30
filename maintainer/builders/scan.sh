#!/usr/bin/env bash
set -euo pipefail
base=${1:?base required}
image=${2:?image required}
reports=${3:?report directory required}
case "$base" in
  runtime-core|runtime-web) exec scripts/scan-image.sh "$image" "$reports" linux/amd64 ;;
  builder) exec python3 maintainer/builders/builder_policy.py "$image" "$reports" ;;
  *) echo "Unknown maintainer image" >&2; exit 2 ;;
esac
