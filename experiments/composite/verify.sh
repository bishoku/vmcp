#!/bin/sh
set -eu
cd "$(dirname "$0")"
tools=$(cd "${1:?provide vmcp-tools checkout path}" && pwd)
cmp contract/package.go ../../core/internal/plugincontract/package.go
cmp contract/exchange.go ../../core/internal/plugincontract/exchange.go
cmp contract/package.go "$tools/internal/contract/package.go"
cmp contract/exchange.go "$tools/internal/contract/exchange.go"
cmp ../../core/internal/plugincontract/wasi.go "$tools/internal/contract/wasi.go"
for file in schema.go plugin.go; do
 cmp "../../core/internal/toolschema/$file" "$tools/internal/toolschema/$file"
done
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd "$tools" && go test ./... && go build -o "$tmp/cli" ./cmd/vmcp-tools)
"$tmp/cli" init "$tmp/example"
(
 cd "$tmp/example"
 go mod edit -replace="github.com/bishoku/vmcp-tools=$tools"
 go mod tidy
 "$tmp/cli" test
 "$tmp/cli" build --compiler go --raw
 mv plugin.vmcp raw.vmcp
 printf 'package main\nvar previousCustomer string\n' > retained.go
 if "$tmp/cli" build --compiler go >check.log 2>&1; then
   echo "build accepted package state" >&2
   exit 1
 fi
 grep -q 'rejects package variables' check.log
 mv retained.go retained.go.disabled
 "$tmp/cli" check --compiler go
 "$tmp/cli" build --compiler go
 "$tmp/cli" validate plugin.vmcp
 "$tmp/cli" mock --package plugin.vmcp
)
verify_embedded() {
 (cd ../../core && VMCP_TEST_RESET_PLUGIN="$tmp/example/plugin.vmcp" go test -count=1 -race ./internal/wasmpool ./internal/wasmhost ./internal/embedded)
}
verify_embedded
VMCP_C0_PACKAGE="$tmp/example/raw.vmcp" go test -count=1 -run "^TestExample$" .
VMCP_C0_PACKAGE="$tmp/example/plugin.vmcp" go test -count=1 -race -v ./...
if [ "${VMCP_TEST_TINYGO:-0}" = 1 ]; then
 (
  cd "$tmp/example"
  "$tmp/cli" check
  "$tmp/cli" mock
  "$tmp/cli" build
  "$tmp/cli" validate plugin.vmcp
  "$tmp/cli" mock --package plugin.vmcp
 )
 verify_embedded
 VMCP_C0_PACKAGE="$tmp/example/plugin.vmcp" go test -count=1 -race -run 'Test(Example|Pool|Worker|SharedCode)' .
fi
