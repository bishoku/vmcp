#!/usr/bin/env bash
# Only synthetic, reviewed packages from build.py belong in this disposable cluster.
set -euo pipefail
packages=$(cd "${1:?directory produced by build.py}" && pwd)
cd "$(dirname "$0")/../../core"
tmp=$(mktemp -d)
name="vmcp-capacity-$(openssl rand -hex 5)"
image="$name:local"
export KUBECONFIG="$tmp/config"
cleanup(){
 if [[ $? != 0 ]]; then
  kubectl get pods || true
  for p in check left right; do kubectl logs "$p" --tail=16 | cut -c1-400 || true; done
 fi
 kind delete cluster --name "$name" || true
 docker image rm "$image" >/dev/null 2>&1 || true
 rm -rf "$tmp"
}
trap cleanup EXIT
mkdir "$tmp/image"
export GOOS=linux CGO_ENABLED=0
go build -o "$tmp/image/gateway" ./cmd/data-plane
go test -tags compositecapacity -c -o "$tmp/image/check" ./internal/controlplane
printf 'FROM alpine:3.23\nCOPY gateway check /\n' >"$tmp/image/Dockerfile"
docker build -q -t "$image" "$tmp/image"
kind create cluster --name "$name" --image kindest/node:v1.32.2 --wait 120s
docker image inspect postgres:17 >/dev/null 2>&1 || docker pull postgres:17
docker save --platform "linux/$(go env GOARCH)" "$image" postgres:17 -o "$tmp/image.tar"
kind load image-archive --name "$name" "$tmp/image.tar"
run(){ kubectl run "$1" --restart=Never --image="$2" --image-pull-policy=Never "${@:3}"; }
run db postgres:17 --env=POSTGRES_PASSWORD=capacity --env=POSTGRES_DB=vmcp -- postgres -c shared_preload_libraries=pg_stat_statements
kubectl expose pod db --port=5432
kubectl wait --for=condition=Ready pod/db --timeout=90s
for i in {1..60}; do kubectl exec db -- pg_isready -h 127.0.0.1 -U postgres && break; sleep 1; done
db=db
common=(--env=VMCP_MCP_20260728=1 --env="VMCP_MASTER_KEY=$(openssl rand -base64 32)")
run check "$image" --env=VMCP_DISPOSABLE_CAPACITY=1 --env="CAPACITY_DEFAULT_MEMORY=${CAPACITY_DEFAULT_MEMORY:-0}" --env="CAPACITY_DB_DELAY_MS=${CAPACITY_DB_DELAY_MS:-0}" "${common[@]}" --env="CAPACITY_SMOKE=${CAPACITY_SMOKE:-0}" --command -- sh -ec '
 while [ ! -f /start ]; do sleep 1; done
 export POD_IP=$(hostname -i)
 exec /check -test.run "^TestCompositeCapacity$" -test.v -test.timeout=25m'
kubectl wait --for=condition=Ready pod/check --timeout=90s
if [[ ${CAPACITY_DB_DELAY_MS:-0} != 0 ]]; then
 kubectl expose pod check --port=5432
 db=check
fi
COPYFILE_DISABLE=1 tar -C "$packages" -cf - . | kubectl exec -i check -- sh -ec 'mkdir /packages; tar -C /packages -xf -; touch /start'
for i in {1..600}; do
 if kubectl logs check | grep -q 'fixture ready'; then break; fi
 [[ $(kubectl get pod check -o jsonpath='{.status.phase}') != Failed ]] || exit 1
 sleep 1
done
kubectl logs check | grep -q 'fixture ready'
for node in left right; do
 run "$node" "$image" "${common[@]}" --env="VMCP_DATABASE_URL=postgres://postgres:capacity@$db:5432/vmcp?sslmode=disable" \
  --env=VMCP_EGRESS_ALLOW_CIDRS=10.244.0.0/16 --env=VMCP_AUDIT_MODE=relax --env=VMCP_HEALTH_INTERVAL=0 \
  --env="VMCP_COMPOSITE_MEMORY_MIB=${CAPACITY_MIB:-2048}" --env=VMCP_COMPOSITE_MIN_IDLE=0 --env=GOMEMLIMIT=1500MiB \
  --overrides='{"spec":{"containers":[{"name":"'"$node"'","resources":{"limits":{"cpu":"2","memory":"2500Mi"}}}]}}' --override-type=strategic \
  --command -- /gateway
 kubectl expose pod "$node" --port=8080
done
kubectl logs -f check
for node in left right; do
  [[ $(kubectl get pod "$node" -o jsonpath='{.status.containerStatuses[0].restartCount}') == 0 ]] || exit 1
  kubectl exec "$node" -- grep -E 'VmHWM|VmRSS' /proc/1/status
done
kubectl exec db -- psql -U postgres -d vmcp -c "select scope,method,stage,status,payload_state,count(*) from audit_events where virtual_server='capacity' group by 1,2,3,4,5 order by 1,2,3,4,5"
kubectl logs check | grep -q -- '--- PASS: TestCompositeCapacity'
kubectl wait --for=jsonpath='{.status.phase}'=Succeeded pod/check --timeout=15s
