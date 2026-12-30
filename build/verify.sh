#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
case "${1:-all}" in
  web) targets=(web-test) ;;
  quick) targets=(core-test) ;;
  integration) targets=(integration) ;;
  all) targets=(web-test integration) ;;
  *) echo "Usage: $0 [quick|web|integration|all]" >&2; exit 2 ;;
esac

project="vmcp-test-$(date +%s)-$$-$RANDOM"
export REPORT_DIR="${REPORT_DIR:-$PWD/artifacts/portable/$project}"
mkdir -p "$REPORT_DIR"
echo "Reports: $REPORT_DIR"
compose() { docker compose -p "$project" -f compose.test.yaml "$@"; }
cleanup() {
  compose down --volumes --remove-orphans --rmi local
}
trap cleanup EXIT
compose build --builder default "${targets[@]}"
for runner in "${targets[@]}"; do
  mkdir -p "$REPORT_DIR/$runner"
  if [[ "$runner" == integration ]]; then
    compose up -d --wait --wait-timeout 180 postgres
  fi
  compose run --rm --no-deps "$runner"
done
