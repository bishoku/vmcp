#!/bin/sh
set -eu
cd "$(dirname "$0")"
here=$PWD
mkdir -p .local/bin .local/managed-certs
LOCAL_CERT_UID=$(id -u)
LOCAL_CERT_GID=$(id -g)
export LOCAL_CERT_UID LOCAL_CERT_GID
version=$(sed -n 's/^appVersion: //p' ../helm/vmcp/Chart.yaml)
if [ ! -f .env ]; then
  (umask 077
   printf 'LAB_MASTER_KEY=%s\nLAB_DB_PASSWORD=%s\nLAB_ADMIN_TOKEN=%s\n' \
     "$(openssl rand -base64 32)" "$(openssl rand -hex 24)" "$(openssl rand -hex 32)" > .env)
fi
case "$(docker info --format '{{.Architecture}}')" in
  aarch64|arm64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) echo 'Unsupported Docker CPU' >&2; exit 1 ;;
esac
(cd ../../core && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -ldflags "-X main.gatewayVersion=$version" -o "$here/.local/bin/" ./cmd/control-plane ./cmd/data-plane ./cmd/fixture-mcp ./cmd/migrate ./cmd/prepare-certs)
(cd ../../web && npm run format && VITE_PUBLIC_GATEWAY_URL=http://127.0.0.1:18080 npm run build -- --outDir "$here/.local/web" --emptyOutDir)
docker compose up -d --wait db customers billing fixture-mcp
docker compose up -d --force-recreate --wait --wait-timeout 120 migrate prepare-certs control-plane data-plane web
echo 'Web http://127.0.0.1:15173'
echo "Read the admin token with sed -n 's/^LAB_ADMIN_TOKEN=//p' $here/.env"
