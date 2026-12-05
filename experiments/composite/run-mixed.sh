#!/bin/sh
# Linux cgroup v2. Only mount the test executable and the checked fixture.
set -eu
bin=${1:?absolute Linux test binary}
pkg=${2:?absolute checked example package}
out=${3:?new output directory}
mkdir "$out"
net=vmcp-c0-$(python3 -c 'import secrets; print(secrets.token_hex(8))')
db="$net-db"
worker="$net-worker"
docker network create --internal "$net" >/dev/null
cleanup(){
 docker rm -fv "$worker" "$db" >/dev/null 2>&1 || :
 docker network rm "$net" >/dev/null
}
trap cleanup EXIT
docker run -d --name "$db" --network "$net" --network-alias pg -e POSTGRES_HOST_AUTH_METHOD=trust postgres:16 >/dev/null
i=0
until docker exec "$db" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; do
 i=$((i+1)); [ "$i" -lt 60 ] || exit 1
 sleep 1
done
run(){
 testname=$1; shift
 cpus=2
 if [ "$testname" = TestC0Pressure ] || [ "$testname" = TestC0Guarded ]; then cpus=1; fi
 docker run --rm --cpus="$cpus" --memory=512m --memory-swap=512m --read-only --tmpfs /tmp \
  -v "$bin:/mixed.test:ro" -v "$pkg:/plugin.vmcp:ro" \
  -e VMCP_C0_PACKAGE=/plugin.vmcp -e GOMAXPROCS="$cpus" -e GOMEMLIMIT=320MiB \
  -e VMCP_REQUIRE_INTEGRATION=1 --entrypoint /mixed.test "$@" postgres:16 -test.v -test.run "^$testname$" -test.timeout 3m
}
gateway(){
 run TestC0Mixed --network "$net" -e "VMCP_TEST_DATABASE_URL=postgres://postgres@pg/postgres?sslmode=disable" \
  -e MODE="$1" -e WORKERS="$2" -e REQUESTS="${REQUESTS:-1000}" -e RATE="${RATE:-200}"
}

run TestToolCallSQLBudget --network "$net" -e "VMCP_TEST_DATABASE_URL=postgres://postgres@pg/postgres?sslmode=disable" >"$out/sql"
run TestC0Idle --network none -e HOSTS="${HOSTS:-7}" >"$out/idle"
for round in $(seq 1 "${ROUNDS:-3}"); do
 for mode in baseline isolated1 pooled1 isolated2 pooled2 separate guarded; do
  file="$out/$round-$mode"
  case "$mode" in
   baseline) gateway baseline 0 >"$file";;
   separate|guarded)
    pressure=TestC0Pressure
    if [ "$mode" = guarded ]; then pressure=TestC0Guarded; fi
    run "$pressure" --network none --name "$worker" -e MODE=pooled -e WORKERS=1 -e SECONDS_LOAD="${WORKER_SECONDS:-12}" >"$file-worker" &
    pid=$!
    until grep -q pressure-ready "$file-worker"; do kill -0 "$pid" || exit 1; sleep 0.1; done
    gateway "$mode" 0 >"$file"
    if grep -q "^--- PASS:" "$file-worker"; then echo "worker ended too early"; exit 1; fi
    kill -0 "$pid" || { echo "increase WORKER_SECONDS to cover the full run"; exit 1; }
    wait "$pid";;
   *) gateway "${mode%?}" "${mode#${mode%?}}" >"$file";;
  esac
  grep RESULT "$file"
 done
done
