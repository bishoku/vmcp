#!/usr/bin/env bash
# Disposable single-node kind cluster. No changes to the current kube context.
set -euo pipefail
plugin=${VMCP_TEST_RESET_PLUGIN:?absolute path to the checked TinyGo template package}
[[ "$plugin" = /* && -f "$plugin" ]] || { echo "Expected an absolute plugin file path" >&2; exit 1; }
cd "$(dirname "$0")/../core"
tmp=$(mktemp -d)
name="vmcp-lag-$(openssl rand -hex 5)"
export KUBECONFIG="$tmp/config"
image="$name:local"
cleanup() {
  if [[ $? != 0 ]]; then
    kubectl get pods || true
    for pod in check fast slow; do kubectl logs "$pod" --tail=35 || true; done
  fi
  kind delete cluster --name "$name"
  docker image rm "$image" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
mkdir "$tmp/image"
export GOOS=linux CGO_ENABLED=0
go build -o "$tmp/image/gateway" ./cmd/data-plane
go test -tags compositepods -c -o "$tmp/image/check" ./internal/controlplane
printf 'FROM alpine:3.23\nCOPY gateway check /\n' >"$tmp/image/Dockerfile"
docker build -q -t "$image" "$tmp/image"
kind create cluster --name "$name" --image kindest/node:v1.32.2 --wait 90s
# Docker Desktop may only have the native layers of a multi-platform tag.
docker image inspect postgres:17 >/dev/null 2>&1 || docker pull postgres:17
docker image inspect redis:7-alpine >/dev/null 2>&1 || docker pull redis:7-alpine
docker save --platform "linux/$(go env GOARCH)" "$image" postgres:17 redis:7-alpine -o "$tmp/images.tar"
kind load image-archive --name "$name" "$tmp/images.tar"
run() { kubectl run "$1" --restart=Never --image="$2" --image-pull-policy=Never "${@:3}"; }
run redis redis:7-alpine
kubectl expose pod redis --port=6379
kubectl wait --for=condition=Ready pod/redis --timeout=90s
run db postgres:17 --env=POSTGRES_PASSWORD=pod-test --env=POSTGRES_DB=vmcp
kubectl expose pod db --port=5432
kubectl wait --for=condition=Ready pod/db --timeout=90s
for i in {1..60}; do kubectl exec db -- pg_isready -h 127.0.0.1 -U postgres && break; sleep 1; done
key=$(openssl rand -base64 32)
common=(--env=VMCP_MCP_20260728=1 --env="VMCP_MASTER_KEY=$key")
run check "$image" "${common[@]}" --env=VMCP_DISPOSABLE_POD_TEST=1 --command -- sh -ec '
  while [ ! -f /package-ready ]; do sleep 1; done
  export POD_IP=$(hostname -i)
  exec /check -test.run "^TestCompositePods$" -test.v -test.timeout=4m'
kubectl wait --for=condition=Ready pod/check --timeout=90s
kubectl exec -i check -- sh -ec 'cat >/plugin.vmcp; touch /package-ready' <"$plugin"
for i in {1..60}; do
  kubectl logs check | grep -q 'fixture ready' && break
  [[ $(kubectl get pod check -o jsonpath='{.status.phase}') != Failed ]] || exit 1
  sleep 1
done
kubectl logs check | grep -q 'fixture ready'
gateway(){
  local node=$1 db='postgres:pod-test@db:5432/vmcp?sslmode=disable'
  if [[ $node == slow ]]; then db='lag:lag-test@db:5432/vmcp?sslmode=disable'; fi
  run "$node" "$image" "${common[@]}" --env="VMCP_DATABASE_URL=postgres://$db" \
    --env=VMCP_EGRESS_ALLOW_CIDRS=10.244.0.0/16 --env=VMCP_COMPOSITE_MEMORY_MIB=128 --env=VMCP_COMPOSITE_MIN_IDLE=1 \
    --env=VMCP_REDIS_URL=redis://redis:6379/0 --env=VMCP_AUTH_MAX_STALE=5s --env=VMCP_HEALTH_INTERVAL=0 --command -- /gateway
}
for node in fast slow; do
  gateway "$node"
  kubectl expose pod "$node" --port=8080
done
for i in {1..180}; do
  kubectl logs check | grep -q 'replace fast pod now' && break
  [[ $(kubectl get pod check -o jsonpath='{.status.phase}') != Failed ]] || exit 1
  sleep 1
done
kubectl logs check | grep -q 'replace fast pod now'
kubectl delete pod fast --grace-period=1 --timeout=30s
kubectl exec check -- sh -ec 'until test -f /survived; do sleep 1; done'
gateway fast
kubectl exec check -- touch /replaced
kubectl logs -f check
kubectl logs check | grep -q -- '--- PASS: TestCompositePods'
kubectl wait --for=jsonpath='{.status.phase}'=Succeeded pod/check --timeout=15s
