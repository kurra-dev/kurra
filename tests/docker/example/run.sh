#!/usr/bin/env bash
# tests/docker/example/run.sh — stands up a local, anonymous OCI registry
# (standing in for a real one like Docker Hub/ghcr.io, so the example
# doesn't depend on real upstream auth) and a *containerized* kurra
# instance in front of it, registers the registry as a tenant upstream,
# then prints the exact `docker login`/`docker pull` commands to run
# against it. See ../README.md's "Working example" section for why
# kurra has to run as a container here (not `make run`'s bare host
# process) and what each piece is doing.
set -euo pipefail

: "${KURRA_TOKEN:?set KURRA_TOKEN first — see ../../README.md}"
: "${KURRA_TENANT_ID:?set KURRA_TENANT_ID first — see ../../README.md}"

REGISTRY_PORT="${REGISTRY_PORT:-5001}"
KURRA_PORT="${KURRA_PORT:-8081}"
# Admin API calls use the IP literal, not "localhost" — NewHostRouter's
# 30s upstream cache would otherwise cache a negative ("no upstream
# named localhost yet") lookup for that hostname from this very request,
# right before we register it under that name below. See ../README.md.
ADMIN_HOST="127.0.0.1:${KURRA_PORT}"
PULL_HOST="localhost:${KURRA_PORT}" # what `docker pull`/`docker login` address

cd "$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

echo "==> Building kurra:dev"
make container-build

echo "==> Starting a local anonymous OCI registry on :${REGISTRY_PORT}"
docker rm -f kurra-example-registry >/dev/null 2>&1 || true
docker run -d --name kurra-example-registry -p "${REGISTRY_PORT}:5000" registry:2 >/dev/null

echo "==> Seeding a test image (hello-world, from Docker Hub, needs internet access once)"
docker pull hello-world:latest >/dev/null
docker tag hello-world:latest "localhost:${REGISTRY_PORT}/library/hello-world:latest"
docker push "localhost:${REGISTRY_PORT}/library/hello-world:latest" >/dev/null

echo "==> Starting kurra as a container on :${KURRA_PORT}"
docker rm -f kurra-example >/dev/null 2>&1 || true
docker run -d --name kurra-example \
  -p "${KURRA_PORT}:${KURRA_PORT}" \
  -e KURRA_ADDR=":${KURRA_PORT}" \
  -e KURRA_DATABASE_URL="postgres://kurra:kurra@host.docker.internal:5432/kurra?sslmode=disable" \
  -e KURRA_ALLOW_PRIVATE_UPSTREAMS=true \
  kurra:dev >/dev/null
# KURRA_ALLOW_PRIVATE_UPSTREAMS: this example deliberately registers an
# upstream_host of host.docker.internal (below) — kurra rejects a
# tenant-configured upstream host that resolves to a loopback/link-local/
# private address by default (SSRF hardening), so this opts back in for
# the local-registry-standing-in-for-a-real-one scenario this script
# exists for. Never set this against a real deployment.

echo "==> Waiting for kurra to become healthy"
for _ in $(seq 1 30); do
  if curl -sf "http://${ADMIN_HOST}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
curl -sf "http://${ADMIN_HOST}/healthz" >/dev/null || {
  echo "kurra never became healthy — check: docker logs kurra-example" >&2
  exit 1
}

echo "==> Registering the local registry as this tenant's OCI upstream"
# Idempotent: drop any prior "localhost" upstream this script's own past
# runs left behind (the hostname is globally unique) before recreating it.
existing="$(curl -f -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "http://${ADMIN_HOST}/api/v1/tenants/${KURRA_TENANT_ID}/upstreams" |
  grep -o '"ID":"[^"]*","TenantID":"[^"]*","Name":"[^"]*","Hostname":"localhost"' |
  grep -o '"ID":"[^"]*"' | head -1 | cut -d'"' -f4 || true)"
if [ -n "${existing:-}" ]; then
  curl -f -H "Authorization: Bearer ${KURRA_TOKEN}" -X DELETE \
    "http://${ADMIN_HOST}/api/v1/tenants/${KURRA_TENANT_ID}/upstreams/${existing}" >/dev/null
fi
curl -f -H "Authorization: Bearer ${KURRA_TOKEN}" -H "Content-Type: application/json" \
  -X POST "http://${ADMIN_HOST}/api/v1/tenants/${KURRA_TENANT_ID}/upstreams" \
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
curl -sf -u "kurra:${KURRA_TOKEN}" "http://${PULL_HOST}/v2/token" >/dev/null || {
  echo "token endpoint did not accept the tenant token" >&2
  exit 1
}

cat <<EOF

==> Ready. Run:

  echo "\$KURRA_TOKEN" | docker login ${PULL_HOST} -u kurra --password-stdin
  docker pull ${PULL_HOST}/library/hello-world:latest
  docker push ${PULL_HOST}/library/hello-world:latest

The push exercises the same Bearer flow on the blob-upload routes — blob
uploads succeed, but the final tag-addressed manifest PUT 400s ("manifest
push must be digest-addressed"). That's an existing, unrelated scope
boundary (see ../README.md's "Push" section), not a regression from this
example.

Tear down afterwards with:

  docker rm -f kurra-example kurra-example-registry
EOF
