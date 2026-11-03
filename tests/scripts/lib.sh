#!/usr/bin/env bash
# tests/scripts/lib.sh — shared helpers for the tests/scripts/functional-*.sh
# suite (`make test-functional`). Sourced by each script, never run
# directly.
#
# Scripts what every tests/<ecosystem>/README.md already documents by
# hand: start `make dev-up` first (or let CI's functional job do it), then
# drive a real client / curl against it and confirm the request landed in
# kurra's own cache, via the same admin usage-API check each README ends
# with. See tests/README.md.
#
# The stack is the kind cluster at https://kurra.local.kurra.dev with a
# self-signed certificate (deploy/kind/.work/tls.crt); KURRA_BASE_URL and
# KURRA_CA_FILE point elsewhere. KURRA_TOKEN defaults to the admin token
# `make dev-up` mints into .dev-admin-token at the repo root.
#
# Every script makes the registries it needs and removes them when it ends
# (functional_mirror, on_exit_delete_registry): the tenant's default mirrors
# are removed once by functional-prepare.sh, so a run fits the unlicensed
# ceiling of ten mirrors.
set -euo pipefail

repo_root() {
  git rev-parse --show-toplevel
}

# The stack's address and certificate follow the KIND_* variables of a
# `make dev-up` that is not on the defaults (another cluster, another port).
if [ -z "${KURRA_BASE_URL:-}" ]; then
  KURRA_BASE_URL="https://kurra.local.kurra.dev"
  if [ -n "${KIND_HTTPS_PORT:-}" ] && [ "${KIND_HTTPS_PORT}" != 443 ]; then
    KURRA_BASE_URL="${KURRA_BASE_URL}:${KIND_HTTPS_PORT}"
  fi
fi
export KURRA_BASE_URL
if [ -z "${KURRA_CA_FILE:-}" ]; then
  KURRA_CA_FILE="$(repo_root)/deploy/kind/.work"
  [ -z "${KIND_CLUSTER:-}" ] || [ "${KIND_CLUSTER}" = kurra-kind ] || KURRA_CA_FILE="${KURRA_CA_FILE}-${KIND_CLUSTER}"
  KURRA_CA_FILE="${KURRA_CA_FILE}/tls.crt"
fi
export KURRA_CA_FILE
export KURRA_TOKEN="${KURRA_TOKEN:-$(cat "$(repo_root)/.dev-admin-token" 2>/dev/null || true)}"

# The host and port of KURRA_BASE_URL. Hostname-addressed registries
# (<slug>.local.kurra.dev) are served through the same ingress, so they share
# the port.
KURRA_HOSTPORT="${KURRA_BASE_URL#*://}"
KURRA_HOST="${KURRA_HOSTPORT%%:*}"
case "$KURRA_HOSTPORT" in
  *:*) KURRA_PORT="${KURRA_HOSTPORT##*:}" ;;
  *) KURRA_PORT=443 ;;
esac
export KURRA_HOSTPORT KURRA_HOST KURRA_PORT
export KURRA_REGISTRY_PORT="${KURRA_REGISTRY_PORT:-$KURRA_PORT}"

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

# kurl is curl with the stack's certificate trusted when it is there, and
# verification skipped otherwise (a throwaway self-signed certificate). A
# failure of curl's own is printed, so a script that dies on it says why.
kurl() {
  if [ -s "$KURRA_CA_FILE" ]; then
    curl -sS --cacert "$KURRA_CA_FILE" "$@"
  else
    curl -sSk "$@"
  fi
}

# basic_auth prints the Authorization value for HTTP Basic with the token as
# the password, on one line whatever base64 wraps at (GNU's wraps at 76).
basic_auth() {
  echo "Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64 | tr -d '\n')"
}

# api is kurl as the admin: `api [curl args] <url>`.
api() {
  kurl -H "Authorization: Bearer ${KURRA_TOKEN}" "$@"
}

# kurra_tenant_id prints the tenant KURRA_TOKEN belongs to, from /api/v1/me.
kurra_tenant_id() {
  local id
  id="$(api "${KURRA_BASE_URL}/api/v1/me" | jq -r '.tenant.id // empty')"
  if [ -z "$id" ]; then
    echo "kurra_tenant_id: KURRA_TOKEN is not accepted by ${KURRA_BASE_URL} — is it stale? (make dev-token)" >&2
    return 1
  fi
  echo "$id"
}

# create_registry prints the id of a registry made from the JSON body on
# stdin, or fails with kurra's answer.
create_registry() {
  local tenant_id out id
  tenant_id="$(kurra_tenant_id)"
  out="$(api -H "Content-Type: application/json" --data-binary @- -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries")"
  id="$(echo "$out" | jq -r '.id // empty')"
  if [ -z "$id" ]; then
    echo "creating a registry failed: ${out}" >&2
    return 1
  fi
  echo "$id"
}

# create_mirror <ecosystem> <slug> <upstream_url> [settings JSON] prints the
# new mirror's id.
create_mirror() {
  local ecosystem="$1" slug="$2" upstream="$3" settings="${4:-}"
  jq -n --arg e "$ecosystem" --arg s "$slug" --arg u "$upstream" --argjson st "${settings:-null}" \
    '{ecosystem: $e, kind: "mirror", slug: $s, upstream_url: $u} + (if $st == null then {} else {settings: $st} end)' |
    create_registry
}

# registry_hostname <id> prints a hostname-addressed registry's hostname.
registry_hostname() {
  local tenant_id
  tenant_id="$(kurra_tenant_id)"
  api "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/$1" | jq -r '.hostname // empty'
}

# delete_registry <id> removes a registry (a soft removal; its slug stays
# taken until the purge, which is why scripts pick slugs of their own).
delete_registry() {
  local tenant_id
  tenant_id="$(kurra_tenant_id)"
  api -o /dev/null -X DELETE "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/$1" || true
}

# wait_for_removal waits out the replicas' registry resolution cache
# (registries.DefaultResolverTTL, 10s), so a removal is seen by every replica
# behind the ingress before a check that depends on it.
wait_for_removal() {
  sleep "${REGISTRY_RESOLVER_SETTLE_SECONDS:-12}"
}

# on_exit_delete_registry <id> removes the registry when the script ends,
# however it ends.
_functional_registries=()
_functional_cleanup() {
  local id
  for id in ${_functional_registries[@]+"${_functional_registries[@]}"}; do
    delete_registry "$id"
  done
}
on_exit_delete_registry() {
  _functional_registries+=("$1")
  trap _functional_cleanup EXIT
}

# functional_slug <ecosystem> prints a slug no other run has used.
functional_slug() {
  echo "func-$1-$(date +%s)-$$"
}

# functional_mirror <ecosystem> <upstream_url> [settings JSON] makes a mirror
# with a slug of its own, removed when the script ends, and leaves the slug in
# FUNCTIONAL_SLUG (and the id in FUNCTIONAL_REGISTRY_ID). Not for a command
# substitution: the exit trap must belong to the script's own shell.
functional_mirror() {
  FUNCTIONAL_SLUG="$(functional_slug "$1")"
  FUNCTIONAL_REGISTRY_ID="$(create_mirror "$1" "$FUNCTIONAL_SLUG" "$2" "${3:-}")" || return 1
  on_exit_delete_registry "$FUNCTIONAL_REGISTRY_ID"
}

# usage_cache_hit_count prints the given ecosystem's current
# cache_hit_count from the admin usage API. Shared by assert_cache_hit
# (a floor check) and assert_cache_hit_delta (an exact-delta check
# around a specific pair of requests) below.
usage_cache_hit_count() {
  local ecosystem="$1"
  local tenant_id usage
  tenant_id="$(kurra_tenant_id)"
  usage="$(api "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/usage")"
  echo "$usage" | jq -r --arg eco "$ecosystem" \
    '[.data[] | select(.ecosystem == $eco) | .cache_hit_count] | add // 0'
}

# Usage counters reach the database in batches (KURRA_USAGE_FLUSH_INTERVAL,
# 5s), so a check waits up to this long for them.
USAGE_SETTLE_SECONDS="${USAGE_SETTLE_SECONDS:-15}"

# assert_cache_hit fails unless the given ecosystem's cache_hit_count is
# >= 1 in the admin usage API — the same check every
# tests/<ecosystem>/README.md ends with.
assert_cache_hit() {
  local ecosystem="$1"
  local hits _
  for _ in $(seq 1 "$USAGE_SETTLE_SECONDS"); do
    hits="$(usage_cache_hit_count "$ecosystem")"
    [ "${hits:-0}" -lt 1 ] || break
    sleep 1
  done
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
  local after got _
  # A rise is waited for; a delta of zero is read once the batch has
  # flushed, so a late count cannot slip past it.
  for _ in $(seq 1 "$USAGE_SETTLE_SECONDS"); do
    after="$(usage_cache_hit_count "$ecosystem")"
    got=$((after - before))
    [ "$expected" -gt 0 ] && [ "$got" -lt "$expected" ] || break
    sleep 1
  done
  if [ "$expected" -eq 0 ]; then
    sleep 6
    after="$(usage_cache_hit_count "$ecosystem")"
    got=$((after - before))
  fi
  if [ "$got" -ne "$expected" ]; then
    echo "expected cache_hit_count delta ${expected} for ecosystem '${ecosystem}', got ${got} (before=${before} after=${after})" >&2
    return 1
  fi
  echo "OK: ecosystem=${ecosystem} cache_hit_count delta=${got}"
}

# assert_status curls a URL (plus any extra curl args) and fails unless
# the response status matches.
assert_status() {
  local expected="$1"
  shift
  local got
  got="$(kurl -o /dev/null -w '%{http_code}' "$@")"
  if [ "$got" != "$expected" ]; then
    echo "expected HTTP ${expected}, got ${got} for: $*" >&2
    return 1
  fi
}

# kind_node_ip prints the kind node's address on the docker network `kind`,
# where the ingress listens on 443 whatever host port it is published on.
kind_node_ip() {
  docker inspect -f '{{with index .NetworkSettings.Networks "kind"}}{{.IPAddress}}{{end}}' \
    "${KIND_CLUSTER:-kurra-kind}-control-plane"
}

# The stack's address from inside a real_client container: the ingress on
# the kind network, always on 443; and the same with the token as the Basic
# password, for clients that take credentials in the URL. A stack on another
# KIND_HTTPS_PORT puts that port in the absolute URLs kurra hands out
# (Composer's metadata URLs, presigned links), which a container cannot
# reach, so the container-driven scripts need the default port.
export KURRA_CLIENT_BASE_URL="https://${KURRA_HOST}"
export KURRA_CLIENT_AUTH_URL="https://x:${KURRA_TOKEN}@${KURRA_HOST}"

# real_client runs a real package-manager client image (composer, dnf,
# bundler/gem, ...) on the kind docker network, with kurra's and the storage
# ingress's names pointed at the node and the stack's certificate as its CA
# bundle, no verification skipped. Inside, kurra is KURRA_CLIENT_BASE_URL.
# Extra args are passed to `docker run` (image first, then the command).
# Usage:
#   real_client [-e VAR=val ...] image cmd...
real_client() {
  local ip
  ip="$(kind_node_ip)"
  [ -n "$ip" ] || { echo "real_client: no kind node on the docker network 'kind' — is the dev stack up?" >&2; return 1; }
  docker run --rm --network kind \
    --add-host "${KURRA_HOST}:${ip}" --add-host "s3.local.kurra.dev:${ip}" \
    -v "${KURRA_CA_FILE}:/kurra-cert.pem:ro" \
    -e SSL_CERT_FILE=/kurra-cert.pem \
    "$@"
}
