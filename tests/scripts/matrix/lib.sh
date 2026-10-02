#!/usr/bin/env bash
# tests/scripts/matrix/lib.sh — shared harness for the real-client matrix
# (`make test-clients`). Sourced by each matrix script, never run directly.
#
# Each script drives a REAL client (mvn, gradle, dotnet, go, crane,
# terraform, npm, ...) from a container against the dev stack that
# `make dev-up` / `make dev-up-ee` already runs, and prints one
# PASS/FAIL line per check. Exits non-zero if any check failed.
#
# Reaching kurra: one throwaway holder container (kurra-matrix-ns-<run>)
# runs socat, forwarding localhost:8080/8081/9000 to host.docker.internal.
# Client containers join its network namespace, so https://localhost:8080
# validates against the dev-tls cert for real (no verification skipped)
# and the S3 redirects kurra issues (localhost:9000) resolve too.
#
# Every container is named kurra-matrix-*, labelled kurra-matrix=<run>,
# and removed on exit, as are the throwaway API token and anything a
# script registers with mx_on_exit. Nothing else on the host is touched.
set -euo pipefail

MX_ROOT="$(git rev-parse --show-toplevel)"
MX_RUN="$(date +%s)-$$"
MX_NS="kurra-matrix-ns-${MX_RUN}"
MX_BASE="${KURRA_BASE_URL:-https://localhost:8080}"
MX_PASS=0
MX_FAIL=0
MX_ARGS=()
MX_CLEANUP=()
MX_TOKEN_ID=""

KURRA_ADMIN_TOKEN="${KURRA_TOKEN:-$(cat "${MX_ROOT}/.dev-admin-token" 2>/dev/null || true)}"
if [ -z "$KURRA_ADMIN_TOKEN" ]; then
  echo "no KURRA_TOKEN and no .dev-admin-token: is the dev stack seeded?" >&2
  exit 2
fi

mx_api() {
  curl -sk -H "Authorization: Bearer ${KURRA_ADMIN_TOKEN}" -H 'Content-Type: application/json' "$@"
}

# mx_on_exit registers a shell command run (best effort, newest first) at exit.
mx_on_exit() {
  MX_CLEANUP+=("$1")
}

mx_cleanup() {
  local i
  for ((i = ${#MX_CLEANUP[@]} - 1; i >= 0; i--)); do
    eval "${MX_CLEANUP[$i]}" >/dev/null 2>&1 || true
  done
  local c
  for c in $(docker ps -aq --filter "label=kurra-matrix=${MX_RUN}"); do
    docker rm -f "$c" >/dev/null 2>&1 || true
  done
  if [ -n "$MX_TOKEN_ID" ]; then
    mx_api -o /dev/null -X DELETE \
      "${MX_BASE}/api/v1/tenants/${MX_TENANT_ID}/tokens/${MX_TOKEN_ID}" || true
  fi
}

# mx_init checks the stack, mints a throwaway admin token on the dev
# tenant (MX_TOKEN, MX_BASIC) and starts the namespace holder.
mx_init() {
  trap mx_cleanup EXIT
  local me
  me="$(mx_api "${MX_BASE}/api/v1/me")"
  MX_TENANT_ID="$(printf '%s' "$me" | jq -r '.tenant.id // empty')"
  if [ -z "$MX_TENANT_ID" ]; then
    echo "dev stack not reachable at ${MX_BASE} (or admin token stale): run make dev-up" >&2
    exit 2
  fi
  local tok
  tok="$(mx_api -X POST -d "{\"name\":\"kurra-matrix-${MX_RUN}\",\"role\":\"admin\"}" \
    "${MX_BASE}/api/v1/tenants/${MX_TENANT_ID}/tokens")"
  MX_TOKEN="$(printf '%s' "$tok" | jq -r '.plaintext // empty')"
  MX_TOKEN_ID="$(printf '%s' "$tok" | jq -r '.id // empty')"
  if [ -z "$MX_TOKEN" ]; then
    echo "could not mint a throwaway token" >&2
    exit 2
  fi
  MX_BASIC="Basic $(printf 'x:%s' "$MX_TOKEN" | base64 | tr -d '\n')"

  docker run -d --name "$MX_NS" --label "kurra-matrix=${MX_RUN}" \
    --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
      for p in 8080 8081 9000; do
        socat TCP-LISTEN:$p,fork,reuseaddr TCP:host.docker.internal:$p &
      done
      wait' >/dev/null
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    docker exec "$MX_NS" sh -c 'nc -z 127.0.0.1 8080' 2>/dev/null && return 0
    sleep 0.5
  done
  echo "namespace holder never came up" >&2
  exit 2
}

# mx_client NAME IMAGE CMD...: run CMD in IMAGE inside the holder's
# namespace, with the dev-tls cert trusted via SSL_CERT_FILE and extra
# docker flags taken from MX_ARGS (cleared after the call).
mx_client() {
  local name="$1" image="$2"
  shift 2
  local args=("${MX_ARGS[@]+"${MX_ARGS[@]}"}")
  MX_ARGS=()
  docker run --rm --name "kurra-matrix-${name}-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    --network "container:${MX_NS}" \
    -v "${MX_ROOT}/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
    -e SSL_CERT_FILE=/kurra-cert.pem -e NODE_EXTRA_CA_CERTS=/kurra-cert.pem \
    "${args[@]+"${args[@]}"}" "$image" "$@"
}

# mx_check NAME CMD...: run CMD, print one PASS/FAIL line, count it. A
# failing command's last output lines follow the FAIL line.
mx_check() {
  local name="$1" out rc
  shift
  set +e
  out="$("$@" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" -eq 0 ]; then
    echo "PASS: ${name}"
    MX_PASS=$((MX_PASS + 1))
  else
    echo "FAIL: ${name} (exit ${rc})"
    printf '%s\n' "$out" | tail -n 15 | sed 's/^/    | /'
    MX_FAIL=$((MX_FAIL + 1))
  fi
}

# mx_finish prints the tally and exits non-zero if any check failed.
mx_finish() {
  echo "SUMMARY: ${MX_PASS} passed, ${MX_FAIL} failed"
  [ "$MX_FAIL" -eq 0 ]
}

# mx_status EXPECTED CURL_ARGS...: assert an HTTP status from the host
# (-k: the dev cert is self-signed; real clients elsewhere trust it).
mx_status() {
  local expected="$1" got
  shift
  got="$(curl -sk -o /dev/null -w '%{http_code}' "$@")"
  if [ "$got" != "$expected" ]; then
    echo "expected HTTP ${expected}, got ${got} for: $*"
    return 1
  fi
}

# mx_header NAME CURL_ARGS...: print a response header's value (case-insensitive).
mx_header() {
  local name="$1"
  shift
  curl -sk -D - -o /dev/null "$@" | awk -v n="$(printf '%s' "$name" | tr 'A-Z' 'a-z')" \
    'BEGIN{FS=": "} tolower($1)==n {sub(/\r$/,"",$2); print $2}'
}

# mx_pull IMAGE: pull a client image once, quietly.
mx_pull() {
  docker image inspect "$1" >/dev/null 2>&1 || docker pull -q "$1" >/dev/null
}
