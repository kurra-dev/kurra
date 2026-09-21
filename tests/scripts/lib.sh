#!/usr/bin/env bash
# tests/scripts/lib.sh — shared helpers for the tests/scripts/functional-*.sh
# suite (`make test-functional`). Sourced by each script, never run
# directly.
#
# Scripts what every tests/<ecosystem>/README.md already documents by
# hand: start `make dev-up` first (or let CI's functional.yml do it),
# then drive a real client / curl against it and confirm the request
# landed in kurra's own cache, via the same admin usage-API check each
# README ends with. See tests/README.md.
#
# KURRA_TOKEN defaults to the plaintext cmd/devseed mints on `make dev-up`
# and saves to .dev-admin-token at the repo root (see its tokenFilePath
# doc) — a real per-run token, never a fixed committed plaintext.
set -euo pipefail

export KURRA_TOKEN="${KURRA_TOKEN:-$(cat "$(git rev-parse --show-toplevel)/.dev-admin-token" 2>/dev/null || true)}"
export KURRA_BASE_URL="${KURRA_BASE_URL:-https://localhost:8080}"
export KURRA_OCI_URL="${KURRA_OCI_URL:-http://localhost:8081}"

repo_root() {
  git rev-parse --show-toplevel
}

# kurra_tenant_id prints the one tenant devseed creates. Unlike the
# token, its ID is a real generated UUID (tenancypg.CreateTenant), not a
# fixed value — so this reads it straight out of Postgres rather than
# guessing. Cached in a file for the life of one `make test-functional`
# run so every script doesn't re-query it.
kurra_tenant_id() {
  local cache="/tmp/kurra-functional-tenant-id"
  if [ ! -s "$cache" ]; then
    docker compose -f "$(repo_root)/deploy/docker-compose.dev.yml" \
      exec -T postgres psql -U kurra -d kurra -tAc 'select id from tenants limit 1' \
      | tr -d '[:space:]' >"$cache"
  fi
  cat "$cache"
}

# assert_cache_hit fails unless the given ecosystem's cache_hit_count is
# >= 1 in the admin usage API — the same check every
# tests/<ecosystem>/README.md ends with.
assert_cache_hit() {
  local ecosystem="$1"
  local tenant_id usage hits
  tenant_id="$(kurra_tenant_id)"
  usage="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/usage")"
  hits="$(echo "$usage" | jq -r --arg eco "$ecosystem" \
    '[.data[] | select(.ecosystem == $eco) | .cache_hit_count] | add // 0')"
  if [ "${hits:-0}" -lt 1 ]; then
    echo "expected cache_hit_count >= 1 for ecosystem '${ecosystem}', got '${hits:-0}'" >&2
    echo "full usage response: $usage" >&2
    return 1
  fi
  echo "OK: ecosystem=${ecosystem} cache_hit_count=${hits}"
}

# assert_status curls a URL (plus any extra curl args) and fails unless
# the response status matches. -k (insecure) is baked in — dev-up's cert
# is a throwaway self-signed one; skipping verification is fine for a
# functional smoke test, unlike terraform's own init below which
# genuinely needs the cert trusted (no -k equivalent in the Terraform CLI).
assert_status() {
  local expected="$1"
  shift
  local got
  got="$(curl -sk -o /dev/null -w '%{http_code}' "$@")"
  if [ "$got" != "$expected" ]; then
    echo "expected HTTP ${expected}, got ${got} for: $*" >&2
    return 1
  fi
}
