#!/usr/bin/env bash
# Isolated kurra stack for the real-client matrix: `stack.sh up|down|status`.
#
# Builds the enterprise dev image from the COMMITTED tree (git archive of
# HEAD plus the enterprise submodule HEAD), so the matrix tests the
# commits on the branch rather than whatever image `make dev-up-ee` last
# built, and runs it as kurra-matrix-kurra with its own postgres
# (kurra-matrix-pg) and a throwaway OCI registry (kurra-matrix-registry).
# The shared dev stack is never touched; only its rustfs (:9000) is reused
# as blob storage. Ports: API/TLS 18080, registry hostnames 18443
# (<slug>.kurra.test: Terraform, Docker and Helm OCI). npm/PyPI/Cargo/RubyGems/Go/Composer/NuGet/Maven/Terraform
# publish limits (and the OCI blob, Helm chart, RPM, apt and apk upload limits) are 1 MiB so the oversize checks need only a 2 MiB body.
# The per-tenant request rate limit is raised: the OCI conformance suite sends
# hundreds of requests a second, two for each call once the token exchange is
# counted.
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
    --build-arg "GO_BUILD_TAGS=enterprise devlicense" \
    --build-arg "GO_LDFLAGS=-X github.com/kurra-dev/kurra/enterprise/license.devPublicKeyBase64=$(cat deploy/dev-license/public.key)" \
    "$ctx" >/dev/null
}

up() {
  if [ ! -f deploy/dev-license/license ] || [ ! -f deploy/dev-tls/cert.pem ]; then
    echo "missing deploy/dev-license or deploy/dev-tls: run make dev-up-ee once" >&2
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
  # The stack's own license under the dev keypair: the one `make dev-up-ee`
  # mints predates hosted registries, which the npm checks need.
  go run -tags enterprise ./enterprise/license/cmd/mint \
    -private-key "$(cat deploy/dev-license/private.key)" -key-id dev -org "*" \
    -features sso,advanced_rbac,artifact_governance,sbom,custom_roles,typosquat_detection,private_registry,hosted_registry,distributed_runtime,advisory_quarantine,osv_proactive_sync,private_network_allowlist,audit_export,workload_identity \
    -max-tenants 1000 -max-upstreams 1000 -expires-in 24h -out "${MX_STATE}/license" >/dev/null

  docker network create "$NET" >/dev/null
  docker run -d --name "$PG" --network "$NET" --label kurra-matrix=stack \
    -e POSTGRES_USER=kurra -e POSTGRES_PASSWORD=kurra -e POSTGRES_DB=kurra postgres:16 >/dev/null
  docker run -d --name "$REG" --label kurra-matrix=stack -p "${REG_PORT}:5000" registry:2 >/dev/null
  local i
  for i in $(seq 1 40); do
    # TCP, not the socket: the image's init server listens on the socket only.
    docker exec "$PG" pg_isready -h 127.0.0.1 -U kurra >/dev/null 2>&1 && break
    sleep 0.5
  done

  # Same settings as deploy/docker-compose.dev.yml's kurra-ee service.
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
    -e KURRA_S3_ENDPOINT=http://host.docker.internal:9000 -e KURRA_S3_PUBLIC_ENDPOINT=http://localhost:9000 \
    -e KURRA_S3_BUCKET=kurra-dev -e KURRA_S3_REGION=us-east-1 \
    -e KURRA_S3_ACCESS_KEY_ID=kurra -e KURRA_S3_SECRET_ACCESS_KEY=kurra123 -e KURRA_S3_FORCE_PATH_STYLE=true \
    -e KURRA_CREDENTIAL_ENCRYPTION_KEY=kurra-dev-local-only-never-use-in-prod \
    -e KURRA_TENANT_BUCKETS_REQUIRED=true \
    -e KURRA_LICENSE_FILE=/dev-license/license \
    -e KURRA_NPM_MAX_PUBLISH_BYTES=1048576 -e KURRA_PYPI_MAX_UPLOAD_BYTES=1048576 -e KURRA_CARGO_MAX_PUBLISH_BYTES=1048576 -e KURRA_RUBYGEMS_MAX_PUSH_BYTES=1048576 -e KURRA_GO_MAX_UPLOAD_BYTES=1048576 -e KURRA_COMPOSER_MAX_UPLOAD_BYTES=1048576 -e KURRA_NUGET_MAX_PUSH_BYTES=1048576 -e KURRA_MAVEN_MAX_DEPLOY_BYTES=1048576 -e KURRA_TERRAFORM_MODULE_MAX_UPLOAD_BYTES=1048576 -e KURRA_TERRAFORM_PROVIDER_MAX_UPLOAD_BYTES=1048576 -e KURRA_OCI_MAX_BLOB_BYTES=1048576 -e KURRA_HELM_MAX_CHART_BYTES=1048576 -e KURRA_RPM_MAX_UPLOAD_BYTES=1048576 -e KURRA_APT_MAX_UPLOAD_BYTES=1048576 -e KURRA_APK_MAX_UPLOAD_BYTES=1048576 \
    -e KURRA_TENANT_RATE_LIMIT=2000 -e KURRA_TENANT_RATE_BURST=4000 -e KURRA_TENANT_CONCURRENCY_LIMIT=200 \
    -e KURRA_BOOTSTRAP_TOKEN_FILE=/tmp/bootstrap-token \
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

  local tenant org owner token
  tenant="$(api "https://localhost:${API_PORT}/api/v1/me" | jq -r .tenant.id)"
  org="$(api "https://localhost:${API_PORT}/api/v1/me" | jq -r .organization.id)"
  # The bootstrapped organization has no owner, and org routes need one:
  # with the bootstrap token, add a tenant admin, make them the first
  # owner, then carry on with a token of theirs.
  owner="$(api -X POST -d '{"email":"matrix-owner@kurra.test","role":"admin"}' \
    "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/users" | jq -r .id)"
  api -X POST -o /dev/null -w 'first owner: %{http_code}\n' \
    -d "{\"user_id\":\"${owner}\",\"role\":\"owner\"}" \
    "https://localhost:${API_PORT}/api/v1/organizations/${org}/memberships"
  token="$(api -X POST -d "{\"name\":\"matrix-admin\",\"role\":\"admin\",\"user_id\":\"${owner}\"}" \
    "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/tokens" | jq -r .plaintext)"
  if [ -z "$token" ] || [ "$token" = "null" ]; then
    echo "could not mint the matrix owner's token" >&2
    exit 1
  fi
  printf '%s' "$token" >"${MX_STATE}/admin-token"
  # Hosted publish needs a tenant bucket (424 otherwise); same rustfs the
  # dev stack's seeded tenant uses.
  api -X PUT -o /dev/null -w 'bucket: %{http_code}\n' \
    -d '{"bucket":"kurra-dev","region":"us-east-1","auth_mode":"static","endpoint":"http://host.docker.internal:9000","public_endpoint":"http://localhost:9000","force_path_style":true,"allow_private_endpoint":true,"access_key_id":"kurra","secret_access_key":"kurra123"}' \
    "https://localhost:${API_PORT}/api/v1/tenants/${tenant}/bucket"

  # The upstream fetchers refuse private addresses; allow the host
  # gateway (where the throwaway registry and rustfs listen) for the org.
  local ip
  for ip in $(docker exec "$APP" getent ahosts host.docker.internal | awk '{print $1}' | sort -u); do
    case "$ip" in *:*) ip="${ip}/128" ;; *) ip="${ip}/32" ;; esac
    api -X POST -o /dev/null -w "allowlist ${ip}: %{http_code}\n" \
      -d "{\"prefix\":\"${ip}\",\"description\":\"kurra-matrix host gateway\"}" \
      "https://localhost:${API_PORT}/api/v1/organizations/${org}/network-allowlist"
  done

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
  for c in "$APP" "$PG" "$REG"; do
    docker rm -f "$c" >/dev/null 2>&1 || true
  done
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -f "${MX_STATE}/admin-token" 2>/dev/null || true
  [ "${1:-}" = quiet ] || echo "matrix stack down"
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  status)
    curl -sk -o /dev/null --fail "https://localhost:${API_PORT}/healthz" && echo "up" || { echo "down"; exit 1; }
    ;;
  *)
    echo "usage: $0 up|down|status" >&2
    exit 2
    ;;
esac
