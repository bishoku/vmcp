#!/bin/sh
set -eu
cd "$(dirname "$0")"
tools=$(cd "${1:?provide vmcp-tools checkout path}" && pwd)
cmp contract/package.go "$tools/internal/contract/package.go"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd "$tools" && go test ./... && go build -o "$tmp/cli" ./cmd/vmcp-tools)
"$tmp/cli" init "$tmp/example"
(
 cd "$tmp/example"
 go mod edit -replace="github.com/bishoku/vmcp-tools=$tools"
 go mod tidy
 "$tmp/cli" test
 "$tmp/cli" build --raw
 mv plugin.vmcp raw.vmcp
 "$tmp/cli" build
 "$tmp/cli" validate plugin.vmcp
)
VMCP_C0_PACKAGE="$tmp/example/raw.vmcp" go test -count=1 -run "^TestExample$" .
VMCP_C0_PACKAGE="$tmp/example/plugin.vmcp" go test -count=1 -race -v ./...
