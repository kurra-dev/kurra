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
# MX_STACK=isolated (default): the stack tests/scripts/matrix/stack.sh builds
# from the committed tree (API :18080). MX_STACK=dev: the running dev stack
# (API :8080), which may be older than the branch under test.
MX_STACK="${MX_STACK:-isolated}"
MX_STATE="${MX_STATE:-${TMPDIR:-/tmp}/kurra-matrix}"
if [ "$MX_STACK" = dev ]; then
  MX_HOST_API=8080
  MX_HOST_OCI=8081
  MX_TOKEN_FILE="${MX_ROOT}/.dev-admin-token"
else
  MX_HOST_API="${MX_PORT_API:-18080}"
  MX_HOST_OCI="${MX_PORT_OCI:-18081}"
  MX_TOKEN_FILE="${MX_STATE}/admin-token"
fi
# Inside client containers kurra is always https://localhost:8080 (the
# holder forwards it); MX_HOST_BASE is the same server seen from the host.
MX_BASE="https://localhost:8080"
MX_HOST_BASE="https://localhost:${MX_HOST_API}"
MX_PASS=0
MX_FAIL=0
MX_ARGS=()
MX_CLEANUP=()
MX_TOKEN_ID=""

KURRA_ADMIN_TOKEN="$(cat "$MX_TOKEN_FILE" 2>/dev/null || true)"
if [ -z "$KURRA_ADMIN_TOKEN" ]; then
  echo "no admin token at ${MX_TOKEN_FILE}: run 'make test-clients-stack-up' (or MX_STACK=dev with make dev-up-ee)" >&2
  exit 2
fi

# mx_api CURL_ARGS... PATH: admin API call from the host; the last argument
# is the path (starting with /api/).
mx_api() {
  local args=("$@") path
  path="${args[${#args[@]} - 1]}"
  unset 'args[${#args[@]}-1]'
  curl -sk -H "Authorization: Bearer ${KURRA_ADMIN_TOKEN}" -H 'Content-Type: application/json' \
    "${args[@]+"${args[@]}"}" "${MX_HOST_BASE}${path}"
}

# mx_api_form CURL_ARGS... PATH: like mx_api but without a JSON content type
# (for -F multipart uploads).
mx_api_form() {
  local args=("$@") path
  path="${args[${#args[@]} - 1]}"
  unset 'args[${#args[@]}-1]'
  curl -sk -H "Authorization: Bearer ${KURRA_ADMIN_TOKEN}" \
    "${args[@]+"${args[@]}"}" "${MX_HOST_BASE}${path}"
}

# mx_curl ARGS...: curl inside the holder's namespace, trusting the dev cert.
mx_curl() {
  docker exec "$MX_CURL_CT" curl -sS --cacert /kurra-cert.pem "$@"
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
      "/api/v1/tenants/${MX_TENANT_ID}/tokens/${MX_TOKEN_ID}" || true
  fi
}

# mx_init checks the stack, mints a throwaway admin token on the dev
# tenant (MX_TOKEN, MX_BASIC) and starts the namespace holder.
mx_init() {
  trap mx_cleanup EXIT
  local me
  me="$(mx_api /api/v1/me)"
  MX_TENANT_ID="$(printf '%s' "$me" | jq -r '.tenant.id // empty')"
  if [ -z "$MX_TENANT_ID" ]; then
    echo "stack not reachable at ${MX_HOST_BASE} (or admin token stale): make test-clients-stack-up" >&2
    exit 2
  fi
  local tok
  tok="$(mx_api -X POST -d "{\"name\":\"kurra-matrix-${MX_RUN}\",\"role\":\"admin\"}" \
    "/api/v1/tenants/${MX_TENANT_ID}/tokens")"
  MX_TOKEN="$(printf '%s' "$tok" | jq -r '.plaintext // empty')"
  MX_TOKEN_ID="$(printf '%s' "$tok" | jq -r '.id // empty')"
  if [ -z "$MX_TOKEN" ]; then
    echo "could not mint a throwaway token" >&2
    exit 2
  fi
  MX_BASIC="Basic $(printf 'x:%s' "$MX_TOKEN" | base64 | tr -d '\n')"

  docker run -d --name "$MX_NS" --label "kurra-matrix=${MX_RUN}" \
    --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
      socat TCP-LISTEN:8080,fork,reuseaddr TCP:host.docker.internal:'"${MX_HOST_API}"' &
      socat TCP-LISTEN:8081,fork,reuseaddr TCP:host.docker.internal:'"${MX_HOST_OCI}"' &
      socat TCP-LISTEN:9000,fork,reuseaddr TCP:host.docker.internal:9000 &
      wait' >/dev/null
  local i
  for i in 1 2 3 4 5 6 7 8 9 10; do
    docker exec "$MX_NS" sh -c 'nc -z 127.0.0.1 8080' 2>/dev/null && break
    sleep 0.5
  done
  mx_pull curlimages/curl:latest
  MX_CURL_CT="kurra-matrix-curl-${MX_RUN}"
  docker run -d --name "$MX_CURL_CT" --label "kurra-matrix=${MX_RUN}" \
    --network "container:${MX_NS}" -v "${MX_ROOT}/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
    --entrypoint sleep curlimages/curl:latest 3600 >/dev/null
  mx_curl -o /dev/null --fail "${MX_BASE}/healthz" || {
    echo "stack not reachable from the namespace holder" >&2
    exit 2
  }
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

# mx_skip NAME REASON: record a check that could not run (not a failure).
MX_SKIP=0
mx_skip() {
  echo "SKIP: $1 ($2)"
  MX_SKIP=$((MX_SKIP + 1))
}

# mx_upstream_ok URL: true if the host can GET URL with a Go-style
# User-Agent (what kurra's own upstream client sends). Registries such as
# Maven Central answer such clients 429 when throttling, which would make
# any mirror check through kurra inconclusive.
mx_upstream_ok() {
  [ "$(curl -s -o /dev/null -w '%{http_code}' -A 'Go-http-client/2.0' --max-time 20 "$1")" = 200 ]
}

# mx_check_not NAME CMD...: like mx_check but PASSes when CMD fails.
mx_check_not() {
  local name="$1" out rc
  shift
  set +e
  out="$("$@" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" -ne 0 ]; then
    echo "PASS: ${name}"
    MX_PASS=$((MX_PASS + 1))
  else
    echo "FAIL: ${name} (command unexpectedly succeeded)"
    printf '%s\n' "$out" | tail -n 15 | sed 's/^/    | /'
    MX_FAIL=$((MX_FAIL + 1))
  fi
}

# mx_check_fails NAME REGEX CMD...: PASSes when CMD fails AND its output
# matches REGEX (so an unrelated breakage is not mistaken for the expected one).
mx_check_fails() {
  local name="$1" regex="$2" out rc
  shift 2
  set +e
  out="$("$@" 2>&1)"
  rc=$?
  set -e
  if [ "$rc" -ne 0 ] && printf '%s' "$out" | grep -Eqi "$regex"; then
    echo "PASS: ${name}"
    MX_PASS=$((MX_PASS + 1))
  else
    echo "FAIL: ${name} (exit ${rc}, output did not match /${regex}/)"
    printf '%s\n' "$out" | tail -n 15 | sed 's/^/    | /'
    MX_FAIL=$((MX_FAIL + 1))
  fi
}

# mx_expect_header NAME REGEX CURL_ARGS...: the response header must match REGEX.
mx_expect_header() {
  local name="$1" regex="$2" got
  shift 2
  got="$(mx_header "$name" "$@")"
  if ! printf '%s' "$got" | grep -Eqi "$regex"; then
    echo "header ${name}: expected /${regex}/, got '${got}'"
    return 1
  fi
}

# mx_finish prints the tally and exits non-zero if any check failed.
mx_finish() {
  echo "SUMMARY: ${MX_PASS} passed, ${MX_FAIL} failed, ${MX_SKIP} skipped"
  [ "$MX_FAIL" -eq 0 ]
}

# mx_status EXPECTED CURL_ARGS...: assert an HTTP status (curl runs in the
# namespace, dev cert verified).
mx_status() {
  local expected="$1" got
  shift
  got="$(mx_curl -o /dev/null -w '%{http_code}' "$@")"
  if [ "$got" != "$expected" ]; then
    echo "expected HTTP ${expected}, got ${got} for: $*"
    return 1
  fi
}

# mx_header NAME CURL_ARGS...: print a response header's value (case-insensitive).
mx_header() {
  local name="$1"
  shift
  mx_curl -D - -o /dev/null "$@" | awk -v n="$(printf '%s' "$name" | tr 'A-Z' 'a-z')" \
    'BEGIN{FS=": "} tolower($1)==n {sub(/\r$/,"",$2); print $2}'
}

# mx_pull IMAGE: pull a client image once, quietly.
mx_pull() {
  docker image inspect "$1" >/dev/null 2>&1 || docker pull -q "$1" >/dev/null
}
