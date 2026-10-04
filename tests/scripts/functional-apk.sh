#!/usr/bin/env bash
# Real `apk` (the official alpine image, apk-tools 2) using a kurra mirror
# registry of the Alpine repository format (the v3.20 main repository),
# created through the registries admin API for the run: it loads APKINDEX.tar.gz
# and installs a package, twice from a cold client so the second run is served
# from kurra's cache; then the registry removed again. The index and the
# package are verified against the Alpine release keys that ship in the image,
# so kurra must have relayed the signed bytes untouched. Alpine has no
# per-user credentials: the kurra token is the Basic password in the
# repository URL.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
slug="functional-test-$(date +%s)"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: ${bearer}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
}
trap cleanup EXIT

# apk_install <slug>: fresh container = cold apk cache.
apk_install() {
  local slug="$1"
  real_client alpine:3.20 sh -c "
    set -e
    cat /kurra-cert.pem >> /etc/ssl/certs/ca-certificates.crt
    apk add --no-cache --repositories-file /dev/null \
      -X https://x:${KURRA_TOKEN}@localhost:8080/apk/${slug}/v3.20/main tzdata
    test -f /usr/share/zoneinfo/UTC"
}

echo "1. Creating an Alpine mirror registry (${slug})"
registry_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"ecosystem\":\"apk\",\"kind\":\"mirror\",\"slug\":\"${slug}\",\"upstream_url\":\"https://dl-cdn.alpinelinux.org/alpine\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "failed to create the apk mirror registry" >&2; exit 1; }

echo "2. The index is relayed and the package is cached after the first download"
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apk/${slug}/v3.20/main/x86_64/APKINDEX.tar.gz"
# HEAD on a package would mean fetching it into the cache: a mirror refuses it.
version="$(curl -sk -H "Authorization: ${basic}" "${KURRA_BASE_URL}/apk/${slug}/v3.20/main/x86_64/APKINDEX.tar.gz" |
  gzip -dc | tar -xOf - APKINDEX | awk -v RS= '/(^|\n)P:tzdata\n/ {for (i = 1; i <= NF; i++) if ($i ~ /^V:/) print substr($i, 3)}')"
[ -n "$version" ] || { echo "tzdata is not in the v3.20 main index" >&2; exit 1; }
package="${KURRA_BASE_URL}/apk/${slug}/v3.20/main/x86_64/tzdata-${version}.apk"
assert_status 405 -I -H "Authorization: ${basic}" "$package"

echo "3. apk add tzdata through the mirror (cold client)"
apk_install "$slug"
echo "4. again from another cold client: the package now comes from kurra's cache"
apk_install "$slug"
assert_cache_hit apk

echo "5. a removed registry is gone"
curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}"
registry_id=""
if apk_install "$slug" >/dev/null 2>&1; then
  echo "apk unexpectedly succeeded against a removed registry" >&2
  exit 1
fi

echo "OK: real apk client used kurra's apk mirror, cache-hit on repeat, registry admin round-tripped"
