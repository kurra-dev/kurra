#!/usr/bin/env bash
# Real `dnf` (the official fedora image) using kurra's pull-through
# yum/dnf repository (the seeded "epel" upstream, EPEL 9 x86_64):
# loads repo metadata and downloads a package, twice from a cold client so
# the second run is served from kurra's cache; then the admin-API
# upstream lifecycle driven by the same client. gpgcheck is off: kurra
# passes repomd.xml/package signatures through untouched but the client
# has no EPEL key imported here.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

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

echo "1. dnf download gpgverify through the seeded epel upstream (cold client)"
dnf_download epel
echo "2. again from another cold client — repodata + package now come from kurra's cache"
dnf_download epel
assert_cache_hit rpm

echo "3. admin API: a new upstream is immediately usable by dnf, and gone after delete"
tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="functional-test-$(date +%s)"
upstream_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"name\":\"Functional test upstream\",\"slug\":\"${slug}\",\"upstream_base\":\"https://download.fedoraproject.org/pub/epel/9/Everything/x86_64\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams" | jq -r '.id')"
[ -n "$upstream_id" ] && [ "$upstream_id" != "null" ] || { echo "failed to create upstream" >&2; exit 1; }
dnf_download "$slug"

curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams/${upstream_id}"
if dnf_download "$slug" >/dev/null 2>&1; then
  echo "dnf unexpectedly succeeded against a deleted upstream" >&2
  exit 1
fi

echo "OK: real dnf client used kurra's rpm mirror, cache-hit on repeat, admin CRUD round-tripped"
