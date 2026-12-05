#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../core"
out=$(mktemp -d "${TMPDIR:-/tmp}/vmcp-audit.XXXXXXXX")
echo "Results in $out"
id=$(docker run -d --rm --cpus 2 --memory 2g -p 127.0.0.1::5432 \
  -e POSTGRES_USER=vmcp -e POSTGRES_PASSWORD=vmcp -e POSTGRES_DB=vmcp_test \
  postgres:17 -c max_connections=200)
trap 'docker stop "$id" >/dev/null' EXIT
for attempt in {1..60}; do
  if docker exec "$id" pg_isready -h 127.0.0.1 -U vmcp -d vmcp_test >/dev/null; then break; fi
  sleep 1
done
port=$(docker port "$id" 5432/tcp)
export VMCP_TEST_DATABASE_URL="postgres://vmcp:vmcp@${port}/vmcp_test?sslmode=disable"
export VMCP_AUDIT_BENCH_SECONDS=${VMCP_AUDIT_BENCH_SECONDS:-3}
{
  git rev-parse HEAD
  git status --short
  go version
  uname -sm
  docker inspect --format '{{.Image}}' "$id"
} >"$out/environment.txt"
status=0
go test -tags auditbench -count=1 -timeout 40m -v -run "^TestAuditBaseline$/${1:-.*}" ./internal/e2e >"$out/run.log" 2>&1 || status=$?
awk '/AUDIT_BASELINE \{/ {sub(/^.*AUDIT_BASELINE /,""); print}' "$out/run.log" | tee "$out/results.jsonl"
if [[ $status != 0 || ! -s "$out/results.jsonl" ]]; then
  tail -25 "$out/run.log" >&2
  exit 1
fi
