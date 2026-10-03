#!/usr/bin/env bash
# Real `dnf` (the official fedora image) using a kurra mirror registry of the
# yum/dnf repository format (EPEL 9 x86_64), created through the registries
# admin API for the run: loads repo metadata and downloads a package, twice
# from a cold client so the second run is served from kurra's cache; then the
# registry removed again. gpgcheck is off: kurra passes repomd.xml/package
# signatures through untouched but the client has no EPEL key imported here.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="functional-test-$(date +%s)"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: ${bearer}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
}
trap cleanup EXIT

# dnf_download <slug>: fresh container = cold dnf metadata + package cache.
dnf_download() {
  local slug="$1"
  real_client fedora:latest bash -c "
    cat > /etc/yum.repos.d/kurra.repo <<REPO
[kurra]
name=kurra
baseurl=https://x:${KURRA_TOKEN}@localhost:8080/rpm/${slug}/
sslcacert=/kurra-cert.pem
gpgcheck=0
repo_gpgcheck=0
REPO
    dnf --disablerepo='*' --enablerepo=kurra download --destdir /out gpgverify &&
    test -s /out/gpgverify-*.noarch.rpm && rpm -qp /out/gpgverify-*.noarch.rpm"
}

echo "1. Creating an EPEL mirror registry (${slug})"
registry_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"ecosystem\":\"rpm\",\"kind\":\"mirror\",\"slug\":\"${slug}\",\"upstream_url\":\"https://download.fedoraproject.org/pub/epel/9/Everything/x86_64\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "failed to create the rpm mirror registry" >&2; exit 1; }

echo "2. dnf download gpgverify through the mirror (cold client)"
dnf_download "$slug"
echo "3. again from another cold client: repodata + package now come from kurra's cache"
dnf_download "$slug"
assert_cache_hit rpm

echo "4. a removed registry is gone"
curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}"
registry_id=""
if dnf_download "$slug" >/dev/null 2>&1; then
  echo "dnf unexpectedly succeeded against a removed registry" >&2
  exit 1
fi

echo "OK: real dnf client used kurra's rpm mirror, cache-hit on repeat, registry admin round-tripped"
