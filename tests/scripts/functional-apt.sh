#!/usr/bin/env bash
# Scripted version of tests/apt/README.md's curl walkthrough — the part
# actually verified against a running server (no apt-get toolchain
# assumed present in CI). apt auth is HTTP Basic, token as the password.
# apt has no default mirror, so the script creates one through the
# registries admin API (deb.debian.org) and removes it at the end.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="functional-test-$(date +%s)"

registry_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"ecosystem\":\"apt\",\"kind\":\"mirror\",\"slug\":\"${slug}\",\"upstream_url\":\"https://deb.debian.org/debian\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
if [ -z "$registry_id" ]; then
  echo "failed to create a functional-test apt mirror registry" >&2
  exit 1
fi

# Release/InRelease/Packages — live-proxied, never cached (the GPG trust
# root a real apt client verifies against).
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease"

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/main/binary-amd64/Packages.gz"

# pool/ — cache-through, immutable once published. hello_2.10-3_amd64.deb
# is Debian's own tutorial package, small and stable across point
# releases within a suite — see tests/apt/README.md if this ever needs
# bumping.
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/pool/main/h/hello/hello_2.10-3_amd64.deb" # cache miss

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/pool/main/h/hello/hello_2.10-3_amd64.deb" # cache hit

# by-hash/ — the content-addressed twin of the logical Packages.gz path
# above; also cache-through. Pull the real hash out of InRelease's own
# SHA256 block rather than hardcoding one, since it changes every time
# Debian's archive updates.
hash="$(curl -sk -H "Authorization: ${basic}" "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease" \
  | grep 'main/binary-amd64/Packages.gz' | awk 'length($1)==64{print $1; exit}')"
if [ -z "$hash" ]; then
  echo "could not find a SHA256 by-hash entry for main/binary-amd64/Packages.gz in InRelease" >&2
  exit 1
fi

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/main/binary-amd64/by-hash/SHA256/${hash}" # cache miss

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/main/binary-amd64/by-hash/SHA256/${hash}" # cache hit

assert_cache_hit apt

# Admin API: removing the registry stops pull-through at once.
assert_status 204 -X DELETE -H "Authorization: ${bearer}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}"

assert_status 404 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease"

echo "OK: apt mirror registry (create -> pull-through -> remove -> 404) round-tripped for real"
