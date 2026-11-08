#!/usr/bin/env bash
# Isolated kurra stack for the real-client matrix: `stack.sh up|down|status`.
#
# Builds the enterprise dev image from the COMMITTED tree (git archive of
# HEAD plus the enterprise submodule HEAD), so the matrix tests the
# commits on the branch rather than whatever image `make dev-up EDITION=enterprise` last
# built, and runs it as kurra-matrix-kurra with its own postgres
# (kurra-matrix-pg) and a throwaway OCI registry (kurra-matrix-registry).
# The shared dev stack is never touched.
#
# Storage is laid out the way a Kubernetes deployment has it: kurra reaches
# its own rustfs (kurra-matrix-rustfs) at an internal address, and clients
# reach it only through a TLS proxy at https://storage.local.kurra.dev
# (kurra-matrix-storage, files/storage-proxy.py) that keeps the Host header
# and path. The tenant bucket carries both addresses. The proxy logs what it
# forwards (host port 19900, /__requests), so a check can prove a client
# followed a presigned URL without sending its kurra credentials. Clients
# trust ${MX_STATE}/ca-bundle.pem, which holds the dev certificate (the
# proxy's) and the registry listener's.
#
# The stack redirects every artifact file (KURRA_REDIRECT_MIN_BYTES=1, since
# test artifacts are small) and signs URLs for MX_PRESIGN_TTL (60s), short
# enough for an expiry check to wait it out. Metadata is revalidated on every
# request (MX_METADATA_FRESHNESS, 0), so a suite that changes its upstream
# sees the change on the next request. The OSV and EPSS feeds are off: no
# suite needs their data, and importing it keeps postgres busy for the whole
# run.
#
# Ports: API/TLS 18080, registry hostnames 18443
# (<slug>.kurra.test: Terraform, Docker and Helm OCI). npm/PyPI/Cargo/RubyGems/Go/Composer/NuGet/Maven/Terraform
# publish limits (and the OCI blob, Helm chart, RPM, apt and apk upload limits) are 1 MiB so the oversize checks need only a 2 MiB body.
# The per-tenant request rate limit is raised: the OCI conformance suite sends
# hundreds of requests a second, two for each call once the token exchange is
# counted.
#
# Homebrew registries reach ghcr.io through kurra-matrix-brewproxy
# (files/homebrew-fault-proxy.py), which passes everything through until a
# suite tells it to fail (admin port 19901). The image is built with the
# test-only homebrewfault tag, which is what reads KURRA_TEST_HOMEBREW_UPSTREAM.
#
# State (admin token, build rev) lives in $MX_STATE (default
# ${TMPDIR:-/tmp}/kurra-matrix), mode 0700.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."

ROOT="$(pwd)"
MX_STATE="${MX_STATE:-${TMPDIR:-/tmp}/kurra-matrix}"
IMAGE="kurra-matrix-ee:dev"
NET="kurra-matrix-net"
PG="kurra-matrix-pg"
APP="kurra-matrix-kurra"
REG="kurra-matrix-registry"
RUSTFS="kurra-matrix-rustfs"
STORAGE="kurra-matrix-storage"
BREWPROXY="kurra-matrix-brewproxy"
BREWPROXY_ADMIN_PORT="${MX_PORT_BREWPROXY_ADMIN:-19901}"
STORAGE_HOST="storage.local.kurra.dev"
STORAGE_PORT="${MX_PORT_STORAGE:-19443}"
STORAGE_ADMIN_PORT="${MX_PORT_STORAGE_ADMIN:-19900}"
# Plain http to the same storage, for the https-to-http downgrade check.
STORAGE_HTTP_PORT="${MX_PORT_STORAGE_HTTP:-19080}"
API_PORT="${MX_PORT_API:-18080}"
REG_PORT="${MX_PORT_REGISTRY:-15001}"
# The registry listener: hostname-addressed registries (Terraform) are served
# at <slug>.kurra.test on this port, over TLS with a throwaway wildcard
# certificate the matrix scripts hand to their clients.
HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
HOSTREG_DOMAIN="kurra.test"

api() {
  curl -sk -H "Authorization: Bearer $(cat "${MX_STATE}/admin-token")" -H 'Content-Type: application/json' "$@"
}

build_image() {
  local rev
  rev="$(git rev-parse HEAD):$(git -C enterprise rev-parse HEAD)"
  if [ -n "${MX_REUSE_IMAGE:-}" ] && docker image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "reusing existing ${IMAGE} (MX_REUSE_IMAGE set)"
    return
  fi
  if [ "$(docker image inspect -f '{{index .Config.Labels "kurra-matrix.rev"}}' "$IMAGE" 2>/dev/null || true)" = "$rev" ]; then
    echo "image ${IMAGE} already built for ${rev}"
    return
  fi
  local ctx
  ctx="$(mktemp -d)"
  # Expand ctx now: a RETURN trap runs after the function's locals are gone.
  trap "rm -rf '$ctx'; trap - RETURN" RETURN
  git archive HEAD | tar -x -C "$ctx"
  mkdir -p "$ctx/enterprise"
  git -C enterprise archive HEAD | tar -x -C "$ctx/enterprise"
  echo "building ${IMAGE} for ${rev}"
  docker build -q -f deploy/Dockerfile -t "$IMAGE" \
    --label "kurra-matrix.rev=${rev}" \
    --build-arg "MAIN_PKG=./enterprise/cmd/kurra" \
    --build-arg "GO_BUILD_TAGS=enterprise devlicense homebrewfault" \
    --build-arg "GO_LDFLAGS=-X github.com/kurra-dev/kurra/enterprise/internal/license.devPublicKeyBase64=$(cat deploy/dev-license/public.key)" \
    "$ctx" >/dev/null
}

# start_storage runs the stack's rustfs (internal address only), creates its
# bucket, and puts the TLS proxy at ${STORAGE_HOST} in front of it.
# MX_STORAGE_REWRITE_HOST=1 starts a misconfigured proxy that rewrites the
# Host header, which must break every presigned URL.
start_storage() {
  docker run -d --name "$RUSTFS" --network "$NET" --label kurra-matrix=stack \
    -e RUSTFS_ACCESS_KEY=kurra -e RUSTFS_SECRET_KEY=kurra123 rustfs/rustfs:latest >/dev/null
  local i
  for i in $(seq 1 60); do
    docker exec "$RUSTFS" curl -fsS http://127.0.0.1:9000/health >/dev/null 2>&1 && break
    sleep 1
  done
  docker run --rm --network "$NET" -e AWS_ACCESS_KEY_ID=kurra -e AWS_SECRET_ACCESS_KEY=kurra123 \
    amazon/aws-cli:2.36.44 --endpoint-url "http://${RUSTFS}:9000" s3 mb s3://kurra-matrix --region us-east-1 >/dev/null
  restart_storage_proxy
}

# restart_storage_proxy (re)starts the TLS proxy, rewriting the Host header
# when MX_STORAGE_REWRITE_HOST is set.
restart_storage_proxy() {
  docker rm -f "$STORAGE" >/dev/null 2>&1 || true
  docker run -d --name "$STORAGE" --network "$NET" --network-alias "$STORAGE_HOST" --label kurra-matrix=stack \
    -p "${STORAGE_PORT}:443" -p "${STORAGE_ADMIN_PORT}:9900" -p "${STORAGE_HTTP_PORT}:80" \
    -v "${ROOT}/deploy/dev-tls:/certs:ro" -v "${ROOT}/tests/scripts/matrix/files/storage-proxy.py:/proxy.py:ro" \
    -e "UPSTREAM=http://${RUSTFS}:9000" -e TLS_CERT=/certs/cert.pem -e TLS_KEY=/certs/key.pem \
    -e "REWRITE_HOST=${MX_STORAGE_REWRITE_HOST:-}" \
    python:3.12-alpine python /proxy.py >/dev/null
  local i
  for i in $(seq 1 30); do
    curl -s -o /dev/null "http://localhost:${STORAGE_ADMIN_PORT}/__requests" && return 0
    sleep 0.5
  done
  echo "storage proxy did not come up" >&2
  return 1
}

up() {
  if [ ! -f deploy/dev-license/license ] || [ ! -f deploy/dev-tls/cert.pem ]; then
    echo "missing deploy/dev-license or deploy/dev-tls: run make dev-up EDITION=enterprise once" >&2
    exit 2
  fi
  build_image
  down quiet
  mkdir -p "$MX_STATE"
  chmod 700 "$MX_STATE"
  # Terraform and OpenTofu accept no certificate they do not trust and need a
  # dotted host, so the listener gets its own wildcard certificate; the
  # clients are handed it as their CA file.
  mkdir -p "${MX_STATE}/registry-tls"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 \
    -keyout "${MX_STATE}/registry-tls/key.pem" -out "${MX_STATE}/registry-tls/cert.pem" \
    -subj "/CN=kurra matrix registry" -addext "subjectAltName=DNS:*.${HOSTREG_DOMAIN}" 2>/dev/null
  chmod 644 "${MX_STATE}/registry-tls/key.pem" "${MX_STATE}/registry-tls/cert.pem"
  cat deploy/dev-tls/cert.pem "${MX_STATE}/registry-tls/cert.pem" >"${MX_STATE}/ca-bundle.pem"
  chmod 644 "${MX_STATE}/ca-bundle.pem"
  # The stack's own license under the dev keypair.
  go run -tags enterprise ./enterprise/cmd/licensemint \
    -private-key "$(cat deploy/dev-license/private.key)" -key-id dev -org "*" \
    -features sso,advanced_rbac,artifact_governance,sbom,custom_roles,typosquat_detection,distributed_runtime,advisory_block,audit_export,workload_identity,registry_signatures \
    -max-tenants 1000 -max-mirrors 1000 -max-hosted-registries 1000 -expires-in 24h -out "${MX_STATE}/license" >/dev/null

  docker network create "$NET" >/dev/null
  docker run -d --name "$PG" --network "$NET" --label kurra-matrix=stack \
    -e POSTGRES_USER=kurra -e POSTGRES_PASSWORD=kurra -e POSTGRES_DB=kurra postgres:16 >/dev/null
  docker run -d --name "$REG" --label kurra-matrix=stack -p "${REG_PORT}:5000" registry:2 >/dev/null
  start_storage
  docker run -d --name "$BREWPROXY" --network "$NET" --label kurra-matrix=stack \
    -p "${BREWPROXY_ADMIN_PORT}:9901" \
    -v "${ROOT}/tests/scripts/matrix/files/homebrew-fault-proxy.py:/proxy.py:ro" \
    python:3.12-alpine python /proxy.py >/dev/null
  local i
  for i in $(seq 1 40); do
    # TCP, not the socket: the image's init server listens on the socket only.
    docker exec "$PG" pg_isready -h 127.0.0.1 -U kurra >/dev/null 2>&1 && break
    sleep 0.5
  done

  # The enterprise dev image with a dev license, as the enterprise stack runs it.
  docker run -d --name "$APP" --network "$NET" --label kurra-matrix=stack \
    --add-host host.docker.internal:host-gateway \
    -p "${API_PORT}:8080" -p "${HOSTREG_PORT}:8443" \
    -v "${ROOT}/deploy/dev-tls:/certs:ro" -v "${MX_STATE}/license:/dev-license/license:ro" \
    -v "${MX_STATE}/registry-tls:/registry-certs:ro" \
    -e KURRA_ADDR=:8080 \
    -e "KURRA_REGISTRY_BASE_DOMAIN=${HOSTREG_DOMAIN}" -e KURRA_REGISTRY_LISTEN_ADDR=:8443 \
    -e KURRA_REGISTRY_TLS_CERT_FILE=/registry-certs/cert.pem -e KURRA_REGISTRY_TLS_KEY_FILE=/registry-certs/key.pem \
    -e "KURRA_DATABASE_URL=postgres://kurra:kurra@${PG}:5432/kurra?sslmode=disable" \
    -e KURRA_TLS_CERT_FILE=/certs/cert.pem -e KURRA_TLS_KEY_FILE=/certs/key.pem \
    -e KURRA_BASE_URL=https://localhost:8080 \
    -e KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT=true \
    -e KURRA_ALLOW_PRIVATE_UPSTREAMS=true \
    -e SSL_CERT_DIR=/etc/ssl/certs:/certs \
    -e KURRA_REDIRECT_MIN_BYTES=1 -e "KURRA_PRESIGN_TTL=${MX_PRESIGN_TTL:-60s}" \
    -e "KURRA_METADATA_FRESHNESS=${MX_METADATA_FRESHNESS:-0}" \
    -e KURRA_OSV_SYNC_ENABLED=false -e KURRA_EPSS_ENABLED=false \
    -e KURRA_CREDENTIAL_ENCRYPTION_KEY=kurra-dev-local-only-never-use-in-prod \
    -e KURRA_LICENSE_FILE=/dev-license/license \
    -e KURRA_NPM_MAX_PUBLISH_BYTES=1048576 -e KURRA_PYPI_MAX_UPLOAD_BYTES=1048576 -e KURRA_CARGO_MAX_PUBLISH_BYTES=1048576 -e KURRA_RUBYGEMS_MAX_PUSH_BYTES=1048576 -e KURRA_GO_MAX_UPLOAD_BYTES=1048576 -e KURRA_COMPOSER_MAX_UPLOAD_BYTES=1048576 -e KURRA_NUGET_MAX_PUSH_BYTES=1048576 -e KURRA_MAVEN_MAX_DEPLOY_BYTES=1048576 -e KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES=1048576 -e KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES=1048576 -e KURRA_OCI_MAX_BLOB_BYTES=1048576 -e KURRA_HELM_MAX_CHART_BYTES=1048576 -e KURRA_RPM_MAX_UPLOAD_BYTES=1048576 -e KURRA_APT_MAX_UPLOAD_BYTES=1048576 -e KURRA_APK_MAX_UPLOAD_BYTES=1048576 \
    -e KURRA_TENANT_RATE_LIMIT=2000 -e KURRA_TENANT_RATE_BURST=4000 -e KURRA_TENANT_CONCURRENCY_LIMIT=200 \
    -e KURRA_BOOTSTRAP_TOKEN_FILE=/tmp/bootstrap-token -e KURRA_BOOTSTRAP_TOKEN_TTL=720h \
    -e "KURRA_TEST_HOMEBREW_UPSTREAM=http://${BREWPROXY}:8080" \
    "$IMAGE" >/dev/null

  for i in $(seq 1 60); do
    curl -sk -o /dev/null --fail "https://localhost:${API_PORT}/healthz" && break
    sleep 1
  done
  curl -sk -o /dev/null --fail "https://localhost:${API_PORT}/healthz" || {
    docker logs "$APP" 2>&1 | tail -20 >&2
    echo "kurra-matrix-kurra did not come up" >&2
    exit 1
  }
  docker exec "$APP" cat /tmp/bootstrap-token >"${MX_STATE}/admin-token"
  chmod 600 "${MX_STATE}/admin-token"

  local tenant
  tenant="$(api "https://localhost:${API_PORT}/api/v1/me" | jq -r .tenant.id)"
  # The bootstrap token is the stack's admin credential; the stack sets its
  # lifetime (KURRA_BOOTSTRAP_TOKEN_TTL) to outlast a long matrix session.
  # The throwaway registry and the stack's storage are on private addresses,
  # which kurra reaches here because the stack sets
  # KURRA_ALLOW_PRIVATE_UPSTREAMS (a test-only setting): an API token carries
  # no organization permissions, so the org's network allowlist can't be
  # managed from this script.

  # Every fetch, publish and download needs a tenant bucket (424 otherwise).
  # kurra reaches rustfs at its internal address; presigned URLs are signed
  # for the public host clients reach through the proxy.
  api -X PUT -o /dev/null -w 'bucket: %{http_code}\n' \
    -d "{\"bucket\":\"kurra-matrix\",\"region\":\"us-east-1\",\"auth_mode\":\"static\",\"endpoint\":\"http://${RUSTFS}:9000\",\"public_endpoint\":\"https://${STORAGE_HOST}\",\"force_path_style\":true,\"access_key_id\":\"kurra\",\"secret_access_key\":\"kurra123\"}" \
    "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/bucket"
  api -X POST "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/bucket/test-connection" |
    jq -c '{ok, reason, public: .public_endpoint.status}'

  # Throwaway OCI upstream with a hello-world image to pull, mirrored as the
  # Docker registry matrix-registry.${HOSTREG_DOMAIN} (the allowlist entry
  # above is what lets the API accept its private address).
  api -X POST -o /dev/null -w 'matrix-registry mirror: %{http_code}\n' \
    -d "{\"ecosystem\":\"docker\",\"kind\":\"mirror\",\"slug\":\"matrix-registry\",\"display_name\":\"matrix registry\",\"upstream_url\":\"http://host.docker.internal:${REG_PORT}\"}" \
    "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/registries"
  docker pull -q hello-world:latest >/dev/null
  docker tag hello-world:latest "localhost:${REG_PORT}/library/hello-world:latest"
  docker push -q "localhost:${REG_PORT}/library/hello-world:latest" >/dev/null
  docker rmi "localhost:${REG_PORT}/library/hello-world:latest" >/dev/null
  echo "matrix stack up: https://localhost:${API_PORT} (registry hostnames :${HOSTREG_PORT})"
}

down() {
  local c
  for c in "$APP" "$PG" "$REG" "$STORAGE" "$RUSTFS" "$BREWPROXY"; do
    docker rm -f "$c" >/dev/null 2>&1 || true
  done
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -f "${MX_STATE}/admin-token" 2>/dev/null || true
  [ "${1:-}" = quiet ] || echo "matrix stack down"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  # storage-proxy [rewrite-host]: restart the storage proxy, misconfigured to
  # rewrite the Host header when asked (for the negative check).
  storage-proxy)
    MX_STORAGE_REWRITE_HOST="$([ "${2:-}" = rewrite-host ] && echo 1 || true)" restart_storage_proxy
    ;;
  status)
    curl -sk -o /dev/null --fail "https://localhost:${API_PORT}/healthz" && echo "up" || { echo "down"; exit 1; }
    ;;
  *)
    echo "usage: $0 up|down|status|storage-proxy [rewrite-host]" >&2
    exit 2
    ;;
esac
