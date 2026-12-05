#!/bin/sh
# Use fresh containers so cgroup memory.peak is independent for every sample.
set -eu
bin=${1:?absolute Linux test binary}
go=${2:?absolute checked Go package}
tiny=${3:?absolute checked TinyGo package}
out=${4:?new output directory}
mkdir "$out"
for round in $(seq 1 "${ROUNDS:-3}"); do
 for compiler in go tinygo; do
  pkg=$go
  if [ "$compiler" = tinygo ]; then pkg=$tiny; fi
  for share in 0 1; do
   file="$out/$round-$compiler-$share"
   docker run --rm --network none --cpus=2 --memory=512m --memory-swap=512m --read-only \
    -v "$bin:/mixed.test:ro" -v "$pkg:/plugin.vmcp:ro" -e VMCP_C0_PACKAGE=/plugin.vmcp \
    -e GOMAXPROCS=2 -e GOMEMLIMIT=320MiB -e SHARE="$share" \
    --entrypoint /mixed.test postgres:16 -test.v -test.run '^TestC0Sharing$' >"$file"
   echo "$file"
   grep -E 'OPEN count=7 |REUSE ' "$file"
  done
 done
done
