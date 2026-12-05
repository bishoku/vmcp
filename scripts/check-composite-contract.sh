#!/bin/sh
set -eu
tools=$(cd "${1:?provide vmcp-tools checkout path}" && pwd)
cd "$(dirname "$0")/../experiments/composite"
cmp contract/package.go ../../core/internal/plugincontract/package.go
cmp contract/exchange.go ../../core/internal/plugincontract/exchange.go
cmp contract/package.go "$tools/internal/contract/package.go"
cmp contract/exchange.go "$tools/internal/contract/exchange.go"
cmp ../../core/internal/plugincontract/wasi.go "$tools/internal/contract/wasi.go"
for file in schema.go plugin.go; do
 cmp "../../core/internal/toolschema/$file" "$tools/internal/toolschema/$file"
done
