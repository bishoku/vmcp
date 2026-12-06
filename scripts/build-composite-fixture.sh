#!/usr/bin/env bash
# Exercise the released CLI and the SDK actually resolved by the gateway fixture.
set -euo pipefail
output=${1:?provide an output package path}
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GOWORK=off GOBIN="$tmp/bin"
cp -R "$root/tests/composite/customer" "$tmp/example"
(
  cd "$tmp/example"
  go install github.com/bishoku/vmcp-tools/cli/cmd/vmcp-tools@v1.1.0
  cli="$GOBIN/vmcp-tools"
  "$cli" version
  tinygo version
  wasm-opt --version
  go mod download
  go mod verify
  sdk=$(go list -mod=readonly -m -f '{{if not .Replace}}{{.Dir}}{{end}}' github.com/bishoku/vmcp-tools)
  test -n "$sdk"
  "$root/scripts/check-composite-contract.sh" "$sdk"
  # Also check the contract embedded by the CLI if it uses a different SDK.
  version=$(go version -m "$cli" | awk '$1=="dep" && $2=="github.com/bishoku/vmcp-tools" {print $3}')
  test -n "$version"
  contract=$(go mod download -json "github.com/bishoku/vmcp-tools@$version" | python3 -c 'import json,sys; print(json.load(sys.stdin)["Dir"])')
  "$root/scripts/check-composite-contract.sh" "$contract"
  for action in test check build; do "$cli" composite-rest "$action"; done
  "$cli" composite-rest validate plugin.vmcp
  "$cli" composite-rest mock --package plugin.vmcp
)
cp "$tmp/example/plugin.vmcp" "$output"
