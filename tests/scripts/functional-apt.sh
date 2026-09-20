#!/usr/bin/env bash
# Scripted version of tests/apt/README.md's curl walkthrough — the part
# actually verified against a running server (no apt-get toolchain
# assumed present in CI). apt auth is HTTP Basic, token as the password.
# Relies on cmd/devseed's pre-seeded "debian" apt upstream
# (deb.debian.org) — unlike every fixed-upstream ecosystem's own script,
# apt has no default upstream to mirror without one configured first.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

# Release/InRelease/Packages — live-proxied, never cached (the GPG trust
# root a real apt client verifies against).
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/dists/bookworm/InRelease"

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/dists/bookworm/main/binary-amd64/Packages.gz"

# pool/ — cache-through, immutable once published. hello_2.10-3_amd64.deb
# is Debian's own tutorial package, small and stable across point
# releases within a suite — see tests/apt/README.md if this ever needs
# bumping.
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb" # cache miss

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/pool/main/h/hello/hello_2.10-3_amd64.deb" # cache hit

# by-hash/ — the content-addressed twin of the logical Packages.gz path
# above; also cache-through. Pull the real hash out of InRelease's own
# SHA256 block rather than hardcoding one, since it changes every time
# Debian's archive updates.
hash="$(curl -sk -H "Authorization: ${basic}" "${KURRA_BASE_URL}/apt/debian/dists/bookworm/InRelease" \
  | grep 'main/binary-amd64/Packages.gz' | awk 'length($1)==64{print $1; exit}')"
if [ -z "$hash" ]; then
  echo "could not find a SHA256 by-hash entry for main/binary-amd64/Packages.gz in InRelease" >&2
  exit 1
fi

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/${hash}" # cache miss

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/debian/dists/bookworm/main/binary-amd64/by-hash/SHA256/${hash}" # cache hit

assert_cache_hit apt

# Admin API: an upstream created for a slug that didn't exist a moment
# ago is immediately pullable, no activation step — and deleting it
# both stops pull-through and cleans up any credential configured on it.
tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="functional-test-$(date +%s)"

upstream_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"name\":\"Functional test upstream\",\"slug\":\"${slug}\",\"upstream_base\":\"https://deb.debian.org/debian\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/apt-upstreams" | jq -r '.id')"
if [ -z "$upstream_id" ] || [ "$upstream_id" = "null" ]; then
  echo "failed to create a functional-test apt upstream" >&2
  exit 1
fi

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease"

assert_status 204 -X DELETE -H "Authorization: ${bearer}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/apt-upstreams/${upstream_id}"

assert_status 404 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease"

echo "OK: apt admin CRUD (create -> pull-through -> delete -> 404) round-tripped for real"
