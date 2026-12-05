#!/usr/bin/env bash
# Build the same checked package for Linux integration and the disposable pod test.
set -euo pipefail
tools=$(cd "${1:?provide vmcp-tools checkout path}" && pwd)
output=${2:?provide an output package path}
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
"$root/scripts/check-composite-contract.sh" "$tools"
tinygo version
wasm-opt --version
(
  cd "$tools"
  go test -race -count=1 ./...
  go build -mod=readonly -o "$tmp/cli" ./cmd/vmcp-tools
)
"$tmp/cli" init "$tmp/example"
(
  cd "$tmp/example"
  go mod edit -replace="github.com/bishoku/vmcp-tools=$tools"
  go mod tidy
  "$tmp/cli" test
  "$tmp/cli" check
  "$tmp/cli" build
  "$tmp/cli" validate plugin.vmcp
  "$tmp/cli" mock --package plugin.vmcp
)
cp "$tmp/example/plugin.vmcp" "$output"
