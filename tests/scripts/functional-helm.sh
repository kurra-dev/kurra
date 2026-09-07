#!/usr/bin/env bash
# Scripted version of tests/helm/README.md, using a dedicated
# ecosystem="helm" upstream (created here) rather than devseed's
# well-known ghcr upstream — that one's seeded with ecosystem "docker"
# (a caching/metering label only, not a routing key — see cmd/devseed's
# doc comment), which would make assert_cache_hit unable to tell a helm
# pull apart from the docker functional test's own hits. Points at
# ghcr.io, the same real upstream tests/helm/README.md already confirmed
# working end-to-end (loki chart fixture). ci-helm.local.kurra.dev is a
# real, kurra-owned wildcard DNS name (see tests/docker/README.md's
# "Well-known upstreams" section) — any label under it resolves to
# 127.0.0.1 with zero local setup, same as the pre-seeded ones.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

HELM_HOST="ci-helm.local.kurra.dev"
tenant_id="$(kurra_tenant_id)"

# Idempotent: drop any prior run's upstream under this hostname first
# (hostname is globally unique) — same pattern as
# tests/docker/example/run.sh.
existing="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/upstreams" |
  jq -r --arg h "$HELM_HOST" '.data[] | select(.hostname == $h) | .id' | head -1)"
if [ -n "${existing:-}" ]; then
  curl -sk -f -H "Authorization: Bearer ${KURRA_TOKEN}" -X DELETE \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/upstreams/${existing}" >/dev/null
fi
curl -sk -f -H "Authorization: Bearer ${KURRA_TOKEN}" -H "Content-Type: application/json" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/upstreams" \
  -d "{\"name\":\"ci-helm\",\"hostname\":\"${HELM_HOST}\",\"upstream_host\":\"ghcr.io\",\"ecosystem\":\"helm\"}" >/dev/null

echo "1. Authenticating with Kurra OCI registry"
echo "$KURRA_TOKEN" | helm registry login "${HELM_HOST}:8081" -u kurra --password-stdin --plain-http

WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

echo "2. Pulling helm chart - cache miss"
helm pull "oci://${HELM_HOST}:8081/therealgambo/k8s-charts/loki" \
  --version 18.11.701+up18.11.7 --plain-http -d "$WORKDIR" # cache miss
rm -f "$WORKDIR"/loki-*.tgz

echo "3. Pulling helm chart - cache hit"
helm pull "oci://${HELM_HOST}:8081/therealgambo/k8s-charts/loki" \
  --version 18.11.701+up18.11.7 --plain-http -d "$WORKDIR" # cache hit

echo "4. Asserting cache hit"
assert_cache_hit helm

echo "5. helm registry logout"
helm registry logout "${HELM_HOST}:8081"
