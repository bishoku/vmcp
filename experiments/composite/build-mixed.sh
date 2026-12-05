#!/bin/sh
# Cross-compile the existing e2e package with an extra test, without changing
# the production module graph or requiring the tools checkout at build time.
set -eu
out=${1:?absolute output binary path}
exp=$(cd "$(dirname "$0")" && pwd)
cd "$exp/../../core"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp go.mod "$tmp/mixed.mod"
cp go.sum "$tmp/mixed.sum"
mod=github.com/bishoku/vmcp/experiments/composite
go mod edit -modfile="$tmp/mixed.mod" -require="$mod@v0.0.0" -replace="$mod=$exp"
python3 - "$exp" >"$tmp/overlay.json" <<'PY'
import json,os,sys
print(json.dumps({"Replace":{os.path.abspath("internal/e2e/composite_mixed_test.go"):sys.argv[1]+"/testdata/mixed/mixed_test.go"}}))
PY
CGO_ENABLED=0 GOOS=linux go test -mod=mod -modfile="$tmp/mixed.mod" -overlay="$tmp/overlay.json" -c -o "$out" ./internal/e2e
