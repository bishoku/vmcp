#!/bin/sh
set -eu
tools=$(cd "${1:?provide vmcp-tools checkout path}" && pwd)
cd "$(dirname "$0")/../core/internal"
# The pinned SDK still mentions the original experiment in its package header.
# Compare the complete shipping sources, including comments, byte for byte.
for file in package.go exchange.go wasi.go reactor.go reactor_test.go; do
 cmp "plugincontract/$file" "$tools/internal/contract/$file"
done
for file in schema.go plugin.go; do
 cmp "toolschema/$file" "$tools/internal/toolschema/$file"
done
