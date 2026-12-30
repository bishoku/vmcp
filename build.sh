#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

usage() {
  echo "Usage: ./build.sh [test [quick|web|integration|all] | images | list | scan [bases] | push]"
  echo "Without arguments, run tests and build all product images locally."
}

compose() { docker compose -f compose.build.yaml "$@"; }

list_images() {
  compose config --images | LC_ALL=C sort
}

# Docker validates the image references. Use its JSON encoder for inspect data.
inventory() {
  local image separator='' details
  printf '[\n'
  while IFS= read -r image; do
    details=$(docker image inspect --format '{{json .Id}}, "size_bytes": {{.Size}}' "$image") || return 1
    printf '%s  {"image": "%s", "id": %s}' "$separator" "$image" "$details"
    separator=$',\n'
  done < "$work/images.txt"
  printf '\n]\n'
}

prepare() {
  mkdir -p "$out"
  work=$(mktemp -d "$out/.inventory.XXXXXXXX")
  trap 'rm -rf "$work"' EXIT
  list_images > "$work/images.txt"
  compose config --services > "$work/services"
  if [[ ! -s "$work/images.txt" || $(sort -u "$work/images.txt" | wc -l) -ne $(wc -l < "$work/services") ]]; then
    echo "Every product service needs a distinct image." >&2
    exit 1
  fi
}

out=${ARTIFACT_DIR:-"$PWD/artifacts"}
export REPORT_DIR=${REPORT_DIR:-"$out/test-results"}
case "${1:-all}" in
  help|-h|--help) usage; exit 0 ;;
  test|scan)
    (( $# <= 2 )) || { usage >&2; exit 2; }
    command=$1
    shift
    if [[ $command == test ]]; then exec ./build/verify.sh "$@"; fi
    exec ./build/scan.sh "$@" ;;
esac
(( $# <= 1 )) || { usage >&2; exit 2; }
case "${1:-all}" in
  list) list_images ;;
  all|images)
    parallel=${BUILD_PARALLELISM:-3}
    [[ $parallel =~ ^[1-9][0-9]*$ ]] || { echo 'BUILD_PARALLELISM must be positive' >&2; exit 2; }
    prepare
    rm -f "$out/images.txt" "$out/images.json"
    if [[ ${1:-all} == all ]]; then ./build/verify.sh; fi
    docker compose --parallel "$parallel" -f compose.build.yaml build --builder default
    inventory > "$work/images.json"
    mv "$work/images.txt" "$out/images.txt"
    mv "$work/images.json" "$out/images.json"
    echo "Verified local images ($out/images.json)"
    cat "$out/images.txt" ;;
  push)
    : "${IMAGE_PREFIX:?Set the destination registry and repository path}"
    : "${IMAGE_TAG:?Set the build tag}"
    prepare
    inventory > "$work/images.json"
    if ! cmp -s "$work/images.json" "$out/images.json"; then
      echo "Local images differ from the build inventory or inventory is missing." >&2
      exit 1
    fi
    compose push ;;
  *) usage >&2; exit 2 ;;
esac
