#!/usr/bin/env bash
# tests/scripts/matrix/lib.sh — shared harness for the real-client matrix
# (`make test-clients`). Sourced by each matrix script, never run directly.
#
# Each script drives a REAL client (mvn, gradle, dotnet, go, crane,
# terraform, npm, ...) from a container against the dev stack that
# `make dev-up` / `make dev-up EDITION=enterprise` already runs, and prints one
# PASS/FAIL line per check. Exits non-zero if any check failed.
#
# Reaching kurra: one throwaway holder container (kurra-matrix-ns-<run>)
# runs socat, forwarding localhost:8080 to kurra and localhost:443 to the
# isolated stack's storage proxy. Client containers join its network
# namespace, so https://localhost:8080 validates against the dev-tls cert
# for real (no verification skipped), and a presigned URL for
# https://storage.local.kurra.dev (which resolves to 127.0.0.1, under the
# same certificate) reaches storage the way a client network would.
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
  MX_TOKEN_FILE="${MX_ROOT}/.dev-admin-token"
else
  MX_HOST_API="${MX_PORT_API:-18080}"
  MX_TOKEN_FILE="${MX_STATE}/admin-token"
fi
# Inside client containers kurra is always https://localhost:8080 (the
# holder forwards it); MX_HOST_BASE is the same server seen from the host.
MX_BASE="https://localhost:8080"
MX_HOST_BASE="https://localhost:${MX_HOST_API}"
# The storage proxy of the isolated stack (see stack.sh): the port the
# holder forwards :443 to, and its request log.
MX_PORT_STORAGE="${MX_PORT_STORAGE:-19443}"
MX_STORAGE_ADMIN="http://localhost:${MX_PORT_STORAGE_ADMIN:-19900}"
MX_STORAGE_HOST="storage.local.kurra.dev"
# MX_CA_BUNDLE trusts both the dev certificate (kurra, the storage proxy) and
# the registry listener's, for clients that are handed one CA file.
MX_CA_BUNDLE="${MX_STATE}/ca-bundle.pem"
MX_PASS=0
MX_FAIL=0
MX_ARGS=()
MX_CLEANUP=()
MX_PRINCIPAL_ID=""

KURRA_ADMIN_TOKEN="$(cat "$MX_TOKEN_FILE" 2>/dev/null || true)"
if [ -z "$KURRA_ADMIN_TOKEN" ]; then
  echo "no admin token at ${MX_TOKEN_FILE}: run 'make test-clients-stack-up' (or MX_STACK=dev with make dev-up EDITION=enterprise)" >&2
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
  if [ -n "$MX_PRINCIPAL_ID" ]; then
    mx_drop_principal "$MX_PRINCIPAL_ID" || true
  fi
}

# mx_mint_token NAME CLASSES [PERMS_JSON]: mint a client token owned by a new
# service principal and print {id, plaintext, sp} (plaintext is empty when it
# could not be minted). CLASSES is "all" or a comma list of verb classes
# (pull, publish, delete); the token holds the registry permissions of those
# classes, or exactly PERMS_JSON (a JSON array) when given. The principal's
# role is a custom role holding every registry permission, or publisher where
# the deployment has no custom roles (then only pull and publish are held).
# mx_drop_principal SP deletes the principal and with it the token.
mx_mint_token() {
  local name="$1" classes="$2" perms="${3:-}" all role sp
  all="$(mx_api /api/v1/permissions | jq -c '[.data[] | select(.registry_scoped)]')"
  case "$(mx_api -o /dev/null -w '%{http_code}' -X POST \
    -d "$(jq -cn --argjson p "$all" '{name: "kurra-matrix-registry-all", description: "Every registry permission, for the matrix tokens", permissions: [$p[].key]}')" \
    "/api/v1/tenants/${MX_TENANT_ID}/roles")" in
    201 | 409) role="kurra-matrix-registry-all" ;;
    *) role="publisher" ;;
  esac
  if [ -z "$perms" ]; then
    perms="$(printf '%s' "$all" | jq -c --arg c "$classes" --arg role "$role" '
      [.[] | . as $p
        | select(($c == "all") or ($c | split(",") | index($p.verb_class)))
        | select($role != "publisher" or $p.verb_class == "pull" or $p.verb_class == "publish")
        | $p.key]')"
  fi
  sp="$(mx_api -X POST -d "$(jq -cn --arg n "$name" --arg r "$role" '{name: $n, role: $r}')" \
    "/api/v1/tenants/${MX_TENANT_ID}/service-principals" | jq -r '.id // empty')"
  [ -n "$sp" ] || { echo '{}'; return 0; }
  mx_api -X POST -d "$(jq -cn --arg n "$name" --argjson p "$perms" '{name: $n, permissions: $p, registry_scope: "all"}')" \
    "/api/v1/tenants/${MX_TENANT_ID}/service-principals/${sp}/tokens" |
    jq -c --arg sp "$sp" '{id: (.id // empty), plaintext: (.plaintext // empty), sp: $sp}'
}

mx_drop_principal() {
  mx_api -o /dev/null -X DELETE "/api/v1/tenants/${MX_TENANT_ID}/service-principals/$1"
}

# The reason every matrix block carries, for a check that the client was told.
MX_BLOCK_REASON="kurra matrix blocked this version"

# mx_block ECOSYSTEM HOSTED NAME VERSION: block one version through a manual
# governance override. HOSTED is true for the package published to a hosted
# registry and false for the mirrors' package of that name, which are
# overridden apart. Prints the status (201 when set). It is called in a
# subshell (a check, or $(...)), so the caller registers the matching
# mx_on_exit "mx_unblock ..." itself.
mx_block() {
  local body
  body="$(jq -cn --arg e "$1" --argjson h "$2" --arg n "$3" --arg v "$4" --arg r "$MX_BLOCK_REASON" \
    '{ecosystem: $e, hosted: $h, name: $n, version: $v, decision: "block", reason: $r}')"
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "$body" "/api/v1/tenants/${MX_TENANT_ID}/artifacts/governance"
}

# mx_unblock ECOSYSTEM HOSTED NAME VERSION: clear what mx_block set. Prints
# the status (204 when cleared).
mx_unblock() {
  mx_api -o /dev/null -w '%{http_code}' -X DELETE -G --data-urlencode "ecosystem=$1" --data-urlencode "hosted=$2" \
    --data-urlencode "name=$3" --data-urlencode "version=$4" "/api/v1/tenants/${MX_TENANT_ID}/artifacts/governance"
}

# mx_init checks the stack, mints a throwaway service-principal token on the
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
  tok="$(mx_mint_token "kurra-matrix-${MX_RUN}" all)"
  MX_TOKEN="$(printf '%s' "$tok" | jq -r '.plaintext // empty')"
  MX_PRINCIPAL_ID="$(printf '%s' "$tok" | jq -r '.sp // empty')"
  if [ -z "$MX_TOKEN" ]; then
    echo "could not mint a throwaway token" >&2
    exit 2
  fi
  MX_BASIC="Basic $(printf 'x:%s' "$MX_TOKEN" | base64 | tr -d '\n')"

  docker run -d --name "$MX_NS" --label "kurra-matrix=${MX_RUN}" \
    --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
      socat TCP-LISTEN:8080,fork,reuseaddr TCP:host.docker.internal:'"${MX_HOST_API}"' &
      socat TCP-LISTEN:9000,fork,reuseaddr TCP:host.docker.internal:9000 &
      socat TCP-LISTEN:443,fork,reuseaddr TCP:host.docker.internal:'"${MX_PORT_STORAGE}"' &
      socat TCP-LISTEN:80,fork,reuseaddr TCP:host.docker.internal:'"${MX_PORT_STORAGE_HTTP:-19080}"' &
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

# ------------------------------------------------------------ delivery mode
# A registry in redirect delivery mode answers a GET for a large artifact
# file with a 307 to a presigned URL on storage.local.kurra.dev. These
# helpers set the mode and check, through the storage proxy's request log,
# that a client followed the URL and sent storage no Authorization header.

# mx_delivery REGISTRY_ID MODE: set a registry's delivery_mode (proxy or
# redirect), keeping its other settings.
mx_delivery() {
  local reg="$1" mode="$2" settings
  settings="$(mx_api "/api/v1/tenants/${MX_TENANT_ID}/registries/${reg}" | jq -c --arg m "$mode" '(.settings // {}) + {delivery_mode: $m}')"
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "{\"settings\":${settings}}" \
    "/api/v1/tenants/${MX_TENANT_ID}/registries/${reg}")" = 200 ]
}

# mx_registry_id KIND ECOSYSTEM SLUG: the id of a registry of the tenant.
mx_registry_id() {
  mx_api "/api/v1/tenants/${MX_TENANT_ID}/registries?limit=200" |
    jq -r --arg k "$1" --arg e "$2" --arg s "$3" '.data[] | select(.kind==$k and .ecosystem==$e and .slug==$s) | .id'
}

# mx_storage_reset clears the storage proxy's request log.
mx_storage_reset() {
  curl -fsS -o /dev/null -X POST "${MX_STORAGE_ADMIN}/__reset"
}

# mx_storage_log prints the storage proxy's request log (JSON).
mx_storage_log() {
  curl -fsS "${MX_STORAGE_ADMIN}/__requests"
}

# mx_storage_followed: since the last reset, at least one GET reached storage
# through the proxy and succeeded, and no request carried Authorization.
mx_storage_followed() {
  local log
  log="$(mx_storage_log)"
  printf '%s' "$log" | jq -e '[.[] | select(.method=="GET" and (.status==200 or .status==206))] | length > 0' >/dev/null || {
    echo "no successful GET reached storage: ${log}"
    return 1
  }
  printf '%s' "$log" | jq -e '[.[] | select(.authorization)] | length == 0' >/dev/null || {
    echo "a request to storage carried an Authorization header: ${log}"
    return 1
  }
}

# mx_storage_untouched: since the last reset, nothing reached storage.
mx_storage_untouched() {
  local log
  log="$(mx_storage_log)"
  printf '%s' "$log" | jq -e 'length == 0' >/dev/null || {
    echo "storage was contacted in proxy mode: ${log}"
    return 1
  }
}

# mx_expect_redirect CURL_ARGS... URL: kurra answers 307 to a presigned URL
# on the storage host (curl does not follow it).
mx_expect_redirect() {
  local got
  got="$(mx_curl -o /dev/null -w '%{http_code} %{redirect_url}' "$@")"
  case "$got" in
    "307 https://${MX_STORAGE_HOST}/"*) ;;
    *)
      echo "expected a 307 to https://${MX_STORAGE_HOST}/..., got: ${got%%\?*}"
      return 1
      ;;
  esac
}

# mx_expect_streamed CURL_ARGS... URL: kurra answers 200 itself.
mx_expect_streamed() {
  mx_status 200 "$@"
}

# mx_sha256: the sha256 (hex) of stdin.
mx_sha256() {
  if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'
}

# mx_sha256_url CURL_ARGS... URL: the sha256 of the bytes a client gets from
# URL, following a redirect (curl drops the credentials on another host).
mx_sha256_url() {
  mx_curl -fL "$@" | mx_sha256
}

# mx_dlv_bytes EXPECTED_SHA256 CURL_ARGS... URL: the bytes a client gets from
# URL, through the redirect, hash to EXPECTED_SHA256.
mx_dlv_bytes() {
  local want="$1" got
  shift
  got="$(mx_sha256_url "$@")"
  [ "$got" = "$want" ] || { echo "bytes of ${*: -1} hash to ${got}, expected ${want}"; return 1; }
}

# mx_dlv_proxy REG CMD...: set the registry to proxy delivery, clear the
# storage log, run CMD (a real client fetching an artifact) and require that
# storage was never contacted.
mx_dlv_proxy() {
  local reg="$1"
  shift
  mx_delivery "$reg" proxy || { echo "could not set proxy delivery on ${reg}"; return 1; }
  mx_storage_reset
  "$@" || return 1
  mx_storage_untouched
}

# mx_dlv_redirect REG CMD...: set the registry to redirect delivery, clear the
# storage log, run CMD (a real client downloading, from an empty client
# cache) and require that it fetched from storage without kurra credentials.
mx_dlv_redirect() {
  local reg="$1"
  shift
  mx_delivery "$reg" redirect || { echo "could not set redirect delivery on ${reg}"; return 1; }
  mx_storage_reset
  "$@" || return 1
  mx_storage_followed
}

# mx_dlv_307 REG CURL_ARGS... URL: set the registry to redirect, then require
# a 307 to storage for the (authorized) GET of an artifact file.
mx_dlv_307() {
  local reg="$1"
  shift
  mx_delivery "$reg" redirect || { echo "could not set redirect delivery on ${reg}"; return 1; }
  mx_expect_redirect "$@"
}

# mx_bucket_public URL: re-save the isolated stack's tenant bucket (see
# stack.sh) with URL as its public endpoint; the stack allows http.
mx_bucket_public() {
  local body
  body="$(jq -nc --arg p "$1" '{bucket: "kurra-matrix", region: "us-east-1", auth_mode: "static",
    endpoint: "http://kurra-matrix-rustfs:9000", public_endpoint: $p, force_path_style: true,
    access_key_id: "kurra", secret_access_key: "kurra123"}')"
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$body" "/api/v1/tenants/${MX_TENANT_ID}/bucket")" = 200 ]
}

# mx_dlv_downgrade REGEX REG CMD...: with the bucket's public endpoint on plain
# http (a redirect from https kurra to http storage) and the registry in
# redirect mode, CMD (a real client download) must FAIL with output matching
# REGEX (the client's own refusal) and never reach storage; the https
# endpoint is put back afterwards.
mx_dlv_downgrade() {
  local re="$1" reg="$2" rc out
  shift 2
  mx_bucket_public "http://${MX_STORAGE_HOST}" || { echo "could not set an http public endpoint"; return 1; }
  mx_delivery "$reg" redirect || return 1
  mx_storage_reset
  set +e
  out="$("$@" 2>&1)"
  rc=$?
  set -e
  mx_bucket_public "https://${MX_STORAGE_HOST}" || { echo "could not restore the https public endpoint"; return 1; }
  [ "$rc" -ne 0 ] || { echo "the client followed a redirect from https to http"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { printf '%s\n' "$out" | tail -n 8; echo "the client failed, but not with its https-to-http refusal (/${re}/)"; return 1; }
  mx_storage_untouched
}

# mx_dlv_restore REG...: put registries back to proxy delivery at exit.
mx_dlv_restore() {
  local r
  for r in "$@"; do
    mx_on_exit "mx_delivery ${r} proxy"
  done
}

# mx_dlv_refused REG: the API refuses redirect on a proxy-only registry (422).
mx_dlv_refused() {
  local reg="$1" code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"settings":{"delivery_mode":"redirect"}}' \
    "/api/v1/tenants/${MX_TENANT_ID}/registries/${reg}")"
  [ "$code" = 422 ] || { echo "redirect on ${reg} answered ${code}, expected 422"; return 1; }
}

# mx_dlv_tenant_init (top level, not inside a check): remember the tenant's
# own settings and put them back at exit. mx_dlv_tenant MODE then sets the
# tenant's delivery_mode, keeping its other settings.
MX_TENANT_OWN_SETTINGS=""
mx_dlv_tenant_init() {
  MX_TENANT_OWN_SETTINGS="$(mx_api "/api/v1/tenants/${MX_TENANT_ID}/settings?include=own" | jq -c '.own')"
  mx_on_exit "mx_api -o /dev/null -X PUT -d '{\"settings\":${MX_TENANT_OWN_SETTINGS}}' /api/v1/tenants/${MX_TENANT_ID}/settings"
}
mx_dlv_tenant() {
  local body
  body="$(printf '%s' "$MX_TENANT_OWN_SETTINGS" | jq -c --arg m "$1" '{settings: (. + {delivery_mode: $m})}')"
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$body" "/api/v1/tenants/${MX_TENANT_ID}/settings")" = 204 ]
}
# mx_dlv_tenant_reset puts the remembered tenant settings back now.
mx_dlv_tenant_reset() {
  mx_api -o /dev/null -X PUT -d "{\"settings\":${MX_TENANT_OWN_SETTINGS}}" "/api/v1/tenants/${MX_TENANT_ID}/settings"
}

# mx_dlv_proxy_only REG CMD...: the registry (an ecosystem that can't
# redirect) refuses redirect with a 422; with the tenant set to redirect the
# registry still streams, so CMD works and storage is untouched.
mx_dlv_proxy_only() {
  local reg="$1"
  shift
  mx_dlv_refused "$reg" || return 1
  mx_dlv_tenant redirect || { echo "could not set the tenant's delivery mode"; return 1; }
  mx_storage_reset
  "$@" || return 1
  mx_storage_untouched
}
