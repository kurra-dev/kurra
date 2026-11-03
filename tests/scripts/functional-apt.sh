#!/usr/bin/env bash
# Scripted version of tests/apt/README.md's curl walkthrough — the part
# actually verified against a running server (no apt-get toolchain
# assumed present in CI). apt auth is HTTP Basic, token as the password.
# The script creates a mirror of deb.debian.org through the registries admin
# API and removes it at the end.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
slug="$(functional_slug apt)"

registry_id="$(create_mirror apt "$slug" https://deb.debian.org/debian)"
on_exit_delete_registry "$registry_id"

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
hash="$(kurl -H "Authorization: ${basic}" "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease" \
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

# Admin API: removing the registry stops pull-through, on every replica once
# their resolution cache has turned over.
assert_status 204 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}"
wait_for_removal

assert_status 404 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/apt/${slug}/dists/bookworm/InRelease"

echo "OK: apt mirror registry (create -> pull-through -> remove -> 404) round-tripped for real"
