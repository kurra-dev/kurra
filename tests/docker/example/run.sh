#!/usr/bin/env bash
# tests/docker/example/run.sh — stands up a local, anonymous OCI registry
# (standing in for a real one like Docker Hub/ghcr.io, so the example
# doesn't depend on real upstream auth) and a *containerized* cachegate
# instance in front of it, registers the registry as a tenant upstream,
# then prints the exact `docker login`/`docker pull` commands to run
# against it. See ../README.md's "Working example" section for why
# cachegate has to run as a container here (not `make run`'s bare host
# process) and what each piece is doing.
set -euo pipefail

: "${CACHEGATE_TOKEN:?set CACHEGATE_TOKEN first — see ../../README.md}"
: "${CACHEGATE_TENANT_ID:?set CACHEGATE_TENANT_ID first — see ../../README.md}"

REGISTRY_PORT="${REGISTRY_PORT:-5001}"
CACHEGATE_PORT="${CACHEGATE_PORT:-8081}"
# Admin API calls use the IP literal, not "localhost" — NewHostRouter's
# 30s upstream cache would otherwise cache a negative ("no upstream
# named localhost yet") lookup for that hostname from this very request,
# right before we register it under that name below. See ../README.md.
ADMIN_HOST="127.0.0.1:${CACHEGATE_PORT}"
PULL_HOST="localhost:${CACHEGATE_PORT}" # what `docker pull`/`docker login` address

cd "$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

echo "==> Building cachegate:dev"
make container-build

echo "==> Starting a local anonymous OCI registry on :${REGISTRY_PORT}"
docker rm -f cachegate-example-registry >/dev/null 2>&1 || true
docker run -d --name cachegate-example-registry -p "${REGISTRY_PORT}:5000" registry:2 >/dev/null

echo "==> Seeding a test image (hello-world, from Docker Hub, needs internet access once)"
docker pull hello-world:latest >/dev/null
docker tag hello-world:latest "localhost:${REGISTRY_PORT}/library/hello-world:latest"
docker push "localhost:${REGISTRY_PORT}/library/hello-world:latest" >/dev/null

echo "==> Starting cachegate as a container on :${CACHEGATE_PORT}"
docker rm -f cachegate-example >/dev/null 2>&1 || true
docker run -d --name cachegate-example \
  -p "${CACHEGATE_PORT}:${CACHEGATE_PORT}" \
  -e CACHEGATE_ADDR=":${CACHEGATE_PORT}" \
  -e CACHEGATE_DATABASE_URL="postgres://cachegate:cachegate@host.docker.internal:5432/cachegate?sslmode=disable" \
  cachegate:dev >/dev/null

echo "==> Waiting for cachegate to become healthy"
for _ in $(seq 1 30); do
  if curl -sf "http://${ADMIN_HOST}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
curl -sf "http://${ADMIN_HOST}/healthz" >/dev/null || {
  echo "cachegate never became healthy — check: docker logs cachegate-example" >&2
  exit 1
}

echo "==> Registering the local registry as this tenant's OCI upstream"
# Idempotent: drop any prior "localhost" upstream this script's own past
# runs left behind (the hostname is globally unique) before recreating it.
existing="$(curl -f -H "Authorization: Bearer ${CACHEGATE_TOKEN}" \
  "http://${ADMIN_HOST}/api/v1/tenants/${CACHEGATE_TENANT_ID}/upstreams" |
  grep -o '"ID":"[^"]*","TenantID":"[^"]*","Name":"[^"]*","Hostname":"localhost"' |
  grep -o '"ID":"[^"]*"' | head -1 | cut -d'"' -f4 || true)"
if [ -n "${existing:-}" ]; then
  curl -f -H "Authorization: Bearer ${CACHEGATE_TOKEN}" -X DELETE \
    "http://${ADMIN_HOST}/api/v1/tenants/${CACHEGATE_TENANT_ID}/upstreams/${existing}" >/dev/null
fi
curl -f -H "Authorization: Bearer ${CACHEGATE_TOKEN}" -H "Content-Type: application/json" \
  -X POST "http://${ADMIN_HOST}/api/v1/tenants/${CACHEGATE_TENANT_ID}/upstreams" \
  -d "{\"name\":\"local-example-registry\",\"hostname\":\"localhost\",\"upstream_host\":\"host.docker.internal:${REGISTRY_PORT}\",\"ecosystem\":\"docker\"}"

echo "==> Confirming the distribution-spec Bearer challenge + token endpoint"
challenge="$(curl -s -D - -o /dev/null "http://${PULL_HOST}/v2/" | grep -i '^www-authenticate:')"
echo "${challenge}"
case "${challenge}" in
  *"Bearer realm="*"/v2/token"*"service=\"${PULL_HOST}\""*) ;;
  *)
    echo "unexpected challenge shape — want a Bearer realm=.../v2/token,service=\"${PULL_HOST}\" challenge" >&2
    exit 1
    ;;
esac
curl -sf -u "cachegate:${CACHEGATE_TOKEN}" "http://${PULL_HOST}/v2/token" >/dev/null || {
  echo "token endpoint did not accept the tenant token" >&2
  exit 1
}

cat <<EOF

==> Ready. Run:

  echo "\$CACHEGATE_TOKEN" | docker login ${PULL_HOST} -u cachegate --password-stdin
  docker pull ${PULL_HOST}/library/hello-world:latest
  docker push ${PULL_HOST}/library/hello-world:latest

The push exercises the same Bearer flow on the blob-upload routes — blob
uploads succeed, but the final tag-addressed manifest PUT 400s ("manifest
push must be digest-addressed"). That's an existing, unrelated scope
boundary (see ../README.md's "Push" section), not a regression from this
example.

Tear down afterwards with:

  docker rm -f cachegate-example cachegate-example-registry
EOF
