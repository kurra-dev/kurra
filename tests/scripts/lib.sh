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

# sha256_hex prints the lowercase hex SHA-256 of stdin, via whichever of
# these coreutils is on PATH (sha256sum on Linux/CI, shasum on macOS,
# openssl as the last-resort fallback everywhere else).
sha256_hex() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  else
    openssl dgst -sha256 | awk '{print $NF}'
  fi
}

# kurra_tenant_id prints the tenant KURRA_TOKEN actually belongs to —
# looked up the same way the server verifies a token (auth.HashToken:
# plain sha256 of the plaintext, compared against api_tokens.token_hash;
# see internal/auth/auth.go), not "the first tenant in the database".
# `select id from tenants limit 1` used to be here and works on a
# freshly bootstrapped devseed database (exactly one tenant), but breaks
# silently — wrong tenant, not an error — the moment a second tenant
# exists, e.g. a long-lived local `dev-up`/`dev-up-ee` stack that's also
# been used for manual testing. Cached in a file for the life of one
# `make test-functional` run so every script doesn't re-query it.
kurra_tenant_id() {
  local cache="/tmp/kurra-functional-tenant-id"
  if [ ! -s "$cache" ]; then
    local token_hash
    token_hash="$(printf '%s' "$KURRA_TOKEN" | sha256_hex)"
    docker compose -f "$(repo_root)/deploy/docker-compose.dev.yml" \
      exec -T postgres psql -U kurra -d kurra -tAc \
      "select tenant_id from api_tokens where token_hash = decode('${token_hash}', 'hex') and revoked_at is null" \
      | tr -d '[:space:]' >"$cache"
  fi
  if [ ! -s "$cache" ]; then
    echo "kurra_tenant_id: no non-revoked api_tokens row matches KURRA_TOKEN — is it stale?" >&2
    return 1
  fi
  cat "$cache"
}

# usage_cache_hit_count prints the given ecosystem's current
# cache_hit_count from the admin usage API. Shared by assert_cache_hit
# (a floor check) and assert_cache_hit_delta (an exact-delta check
# around a specific pair of requests) below.
usage_cache_hit_count() {
  local ecosystem="$1"
  local tenant_id usage
  tenant_id="$(kurra_tenant_id)"
  usage="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/usage")"
  echo "$usage" | jq -r --arg eco "$ecosystem" \
    '[.data[] | select(.ecosystem == $eco) | .cache_hit_count] | add // 0'
}

# assert_cache_hit fails unless the given ecosystem's cache_hit_count is
# >= 1 in the admin usage API — the same check every
# tests/<ecosystem>/README.md ends with.
assert_cache_hit() {
  local ecosystem="$1"
  local hits
  hits="$(usage_cache_hit_count "$ecosystem")"
  if [ "${hits:-0}" -lt 1 ]; then
    echo "expected cache_hit_count >= 1 for ecosystem '${ecosystem}', got '${hits:-0}'" >&2
    return 1
  fi
  echo "OK: ecosystem=${ecosystem} cache_hit_count=${hits}"
}

# assert_cache_hit_delta fails unless the given ecosystem's
# cache_hit_count has moved by exactly `expected` since `before` (a
# value captured earlier via usage_cache_hit_count) — tighter than
# assert_cache_hit's plain ">= 1 somewhere", for proving a *specific*
# request was or wasn't counted as a hit (e.g. a cold miss must not
# move the counter at all; the following repeat request must move it by
# exactly one).
assert_cache_hit_delta() {
  local ecosystem="$1" before="$2" expected="$3"
  local after got
  after="$(usage_cache_hit_count "$ecosystem")"
  got=$((after - before))
  if [ "$got" -ne "$expected" ]; then
    echo "expected cache_hit_count delta ${expected} for ecosystem '${ecosystem}', got ${got} (before=${before} after=${after})" >&2
    return 1
  fi
  echo "OK: ecosystem=${ecosystem} cache_hit_count delta=${got}"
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

# kurra_container prints the name of the running kurra container
# (dev-up's `kurra`, or dev-up-ee's `kurra-ee`).
kurra_container() {
  docker ps --format '{{.Names}}' | grep -E 'kurra(-ee)?-1$' | head -1
}

# real_client runs a real package-manager client image (composer, dnf,
# bundler/gem, ...) inside the *kurra container's own network namespace*:
# there, https://localhost:8080 is kurra itself, so the dev-up TLS cert
# (SAN localhost) validates for real — the client is handed the cert as
# its CA bundle, no verification skipped. Extra args are passed to
# `docker run` (image first, then the command). Usage:
#   real_client [-e VAR=val ...] image cmd...
real_client() {
  docker run --rm \
    --network "container:$(kurra_container)" \
    -v "$(repo_root)/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
    -e SSL_CERT_FILE=/kurra-cert.pem \
    "$@"
}
