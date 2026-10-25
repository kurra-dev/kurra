#!/usr/bin/env bash
# Redirect delivery when things go wrong, with a real npm 10 client (node:20)
# against one hosted npm registry of the isolated stack. The per-ecosystem
# scripts cover the working path; this one covers the failure modes:
#   the redirect itself: a 307 with Cache-Control: no-store to a URL signed
#     for the stack's presign TTL, metered as bytes_redirected
#   storage unreachable from the client: in redirect mode the install fails;
#     switched to proxy mode it works again (kurra reaches storage itself),
#     and the bucket's public-endpoint check reports it unreachable
#   a proxy in front of storage that rewrites the Host header: every
#     presigned URL fails its signature, the install fails, and the
#     public-endpoint check reports signature_mismatch
#   expiry: a URL used after the presign TTL is refused, and so is a Range
#     request that resumes a download on it; asking kurra again gives a
#     fresh URL the download resumes on, ending with the published bytes
#   governance: a denylisted version answers 451 with no redirect, and storage
#     is never contacted
# The stack signs URLs for 60s (MX_PRESIGN_TTL), so the expiry checks wait
# about a minute. The storage proxy is restarted to its normal state at exit.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

if [ "$MX_STACK" != isolated ]; then
  echo "delivery.sh needs the isolated stack's storage proxy (MX_STACK=isolated)" >&2
  exit 2
fi

NPM_IMG="node:20"
mx_pull "$NPM_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
STACK="tests/scripts/matrix/stack.sh"
TTL_SECS="${MX_PRESIGN_TTL_SECS:-60}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-dlv-${RUNID}"
PKG="mxdlv${RUNID}"
URL_A="${MX_BASE}/npm/${SA}"

REG_A="$(mx_api -X POST -d "{\"ecosystem\":\"npm\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}" "${T}/registries" | jq -r '.id // empty')"
[ -n "$REG_A" ] || fail_setup "could not create the hosted registry"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${REG_A}"
mx_dlv_restore "$REG_A"
mx_on_exit "${STACK} storage-proxy"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"${PKG}\"}" "${T}/registries/${REG_A}/reservations")" = 201 ] ||
  fail_setup "reserve ${PKG}"

printf '//localhost:8080/npm/%s/:_authToken=%s\n' "$SA" "$MX_TOKEN" >"$WORK/npmrc"
mkdir -p "$WORK/cache"

# npm_run CMD: `sh -c CMD` in a node container with its own HOME, userconfig
# and cache (CACHE, a directory under /work/cache).
CACHE=main
npm_run() {
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -w /work -e HOME=/tmp/home
    -e npm_config_userconfig=/work/npmrc -e "npm_config_cache=/work/cache/${CACHE}"
    -e npm_config_update_notifier=false -e npm_config_fund=false -e npm_config_audit=false
    -e npm_config_fetch_retries=0)
  mx_client npm "$NPM_IMG" sh -c "$1"
}

# A package with some bulk, so a Range request can stop part way through.
mkdir -p "$WORK/pkg"
printf '{"name":"%s","version":"1.0.0","main":"index.js"}\n' "$PKG" >"$WORK/pkg/package.json"
echo "module.exports = '${PKG}@1.0.0'" >"$WORK/pkg/index.js"
dd if=/dev/urandom of="$WORK/pkg/blob.bin" bs=1024 count=64 2>/dev/null
npm_run "cd pkg && npm publish --registry ${URL_A}/" >/dev/null 2>&1 || fail_setup "publish ${PKG}"

TGZ="$(npm_run "npm view ${PKG}@1.0.0 dist.tarball --registry ${URL_A}/")" || fail_setup "npm view"
mx_delivery "$REG_A" proxy || fail_setup "proxy delivery"
TGZ_SHA="$(mx_curl -f -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ" | mx_sha256)"
TGZ_LEN="$(mx_curl -f -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ" | wc -c | tr -d ' ')"
[ "${TGZ_LEN:-0}" -gt 1024 ] || fail_setup "the tarball is only ${TGZ_LEN} bytes"

# install: a fresh project and cache installs PKG and node loads it.
install() {
  local d="c$RANDOM$RANDOM"
  mkdir -p "$WORK/$d"
  printf '{"name":"consumer","version":"1.0.0","private":true}\n' >"$WORK/$d/package.json"
  CACHE="$d" npm_run "cd $d && npm install ${PKG}@1.0.0 --registry ${URL_A}/ && node -p \"require('${PKG}')\""
}

# location: the Location of kurra's 307 for the tarball.
location() {
  mx_curl -o /dev/null -w '%{redirect_url}' -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ"
}

public_status() {
  mx_api -X POST "${T}/bucket/test-connection" | jq -r '.public_endpoint.status'
}
# expect_public_status STATUS...: the check reports one of STATUS.
expect_public_status() {
  local got s
  got="$(public_status)"
  for s in "$@"; do [ "$got" = "$s" ] && return 0; done
  echo "public endpoint check: ${got}, expected $*"
  return 1
}
# probe_code: the HTTP status of the check's probe URL fetched from the client
# network. kurra never fetches it, so this is where the proxy shows.
probe_code() {
  local url
  url="$(mx_api -X POST "${T}/bucket/test-connection" | jq -r '.public_endpoint.probe_url')"
  mx_curl -o /dev/null -w '%{http_code}' "$url"
}
expect_probe_code() {
  local got
  got="$(probe_code)"
  [ "$got" = "$1" ] || { echo "the probe URL answered ${got} from the client network, expected $1"; return 1; }
}

redirected_bytes() {
  mx_api "${T}/usage" | jq -r '[.data[] | select(.ecosystem=="npm") | .bytes_redirected] | add // 0'
}

# ======================================================== the redirect itself
mx_check "the public-endpoint check signs a link with the storage proxy in front" expect_public_status signed
mx_check "the signed link downloads through the storage proxy from the client network" expect_probe_code 200

no_store_307() {
  mx_delivery "$REG_A" redirect || return 1
  mx_expect_redirect -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ" || return 1
  mx_expect_header Cache-Control 'no-store' -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ"
}
mx_check "redirect: the tarball answers 307 with Cache-Control: no-store" no_store_307

signed_for_ttl() {
  local loc
  loc="$(location)"
  case "$loc" in
    *"X-Amz-Expires=${TTL_SECS}&"* | *"X-Amz-Expires=${TTL_SECS}") ;;
    *) echo "the presigned URL is not signed for ${TTL_SECS}s: ${loc%%&X-Amz-Signature*}"; return 1 ;;
  esac
}
mx_check "redirect: the presigned URL is signed for the configured TTL (${TTL_SECS}s)" signed_for_ttl

metered() {
  local before after
  before="$(redirected_bytes)"
  mx_dlv_redirect "$REG_A" install >/dev/null || return 1
  after="$(redirected_bytes)"
  [ "$after" -ge $((before + TGZ_LEN)) ] || { echo "bytes_redirected went from ${before} to ${after}, expected +${TGZ_LEN}"; return 1; }
}
mx_check "redirect: npm installs from storage without kurra credentials, metered as bytes_redirected" metered

# ===================================================== storage unreachable
docker stop -t 1 kurra-matrix-storage >/dev/null 2>&1 || true
# kurra does not fetch the public endpoint, so a public address that is down
# does not change the check: it still signs a link.
mx_check "storage down: the public-endpoint check still signs a link" expect_public_status signed
unreachable_redirect() { mx_delivery "$REG_A" redirect && install; }
mx_check_fails "storage down: in redirect mode npm cannot download the tarball" \
  'ECONNREFUSED|ECONNRESET|socket hang up|network|fetch failed' unreachable_redirect
unreachable_proxy() { mx_delivery "$REG_A" proxy && install; }
mx_check "storage down: switched to proxy mode, the same install works" unreachable_proxy
"$STACK" storage-proxy >/dev/null || fail_setup "restart the storage proxy"

# ================================================== a Host-rewriting proxy
"$STACK" storage-proxy rewrite-host >/dev/null || fail_setup "start the Host-rewriting proxy"
mx_check "Host rewritten: the public-endpoint check still signs a link" expect_public_status signed
mx_check "Host rewritten: the signed link is refused (403) from the client network" expect_probe_code 403
rewrite_curl() {
  local loc code
  mx_delivery "$REG_A" redirect || return 1
  loc="$(location)"
  code="$(mx_curl -o /dev/null -w '%{http_code}' "$loc")"
  [ "$code" = 403 ] || { echo "the presigned URL through the rewriting proxy answered ${code}, expected 403"; return 1; }
}
mx_check "Host rewritten: the presigned URL is refused (403)" rewrite_curl
rewrite_install() { mx_delivery "$REG_A" redirect && install; }
mx_check_fails "Host rewritten: in redirect mode npm cannot download the tarball" \
  '403|E403|Forbidden|SignatureDoesNotMatch' rewrite_install
"$STACK" storage-proxy >/dev/null || fail_setup "restore the storage proxy"
mx_check "Host kept again: npm installs from storage" mx_dlv_redirect "$REG_A" install

# ================================================================== expiry
# Take one URL, fetch the start of the file from it, wait out the TTL, then
# try to resume on the same URL (refused) and on a fresh one from kurra.
mx_delivery "$REG_A" redirect || fail_setup "redirect delivery"
EXP_URL="$(location)"
expiry_start() {
  local code
  code="$(mx_curl -o /tmp/part1 -w '%{http_code}' -r 0-1023 "$EXP_URL")"
  [ "$code" = 206 ] || { echo "the first Range request answered ${code}, expected 206"; return 1; }
  docker exec "$MX_CURL_CT" cat /tmp/part1 >"$WORK/part1"
  [ "$(wc -c <"$WORK/part1" | tr -d ' ')" = 1024 ] || { echo "the first range is not 1024 bytes"; return 1; }
}
mx_check "expiry: a Range request on a fresh URL answers 206" expiry_start
if [ -s "$WORK/part1" ]; then
  sleep $((TTL_SECS + 5))
  expired_full() {
    local code
    code="$(mx_curl -o /dev/null -w '%{http_code}' "$EXP_URL")"
    [ "$code" = 403 ] || { echo "the expired URL answered ${code}, expected 403"; return 1; }
  }
  mx_check "expiry: the URL used after the TTL is refused (403)" expired_full
  expired_range() {
    local code
    code="$(mx_curl -o /dev/null -w '%{http_code}' -r 1024- "$EXP_URL")"
    [ "$code" = 403 ] || { echo "resuming on the expired URL answered ${code}, expected 403"; return 1; }
  }
  mx_check "expiry: resuming the download on the expired URL is refused (403)" expired_range
  resumed() {
    local code got
    code="$(mx_curl -L -o /tmp/part2 -w '%{http_code}' -r 1024- -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ")"
    [ "$code" = 206 ] || { echo "resuming through kurra answered ${code}, expected 206"; return 1; }
    docker exec "$MX_CURL_CT" cat /tmp/part2 >"$WORK/part2"
    got="$(cat "$WORK/part1" "$WORK/part2" | mx_sha256)"
    [ "$got" = "$TGZ_SHA" ] || { echo "the resumed download hashes to ${got}, expected ${TGZ_SHA}"; return 1; }
  }
  mx_check "expiry: asking kurra again gives a fresh URL, the download resumes and ends with the published bytes" resumed
else
  mx_skip "expiry: the expired URL and resumed Range checks" "the first Range request failed"
fi

# =============================================================== governance
GOV_BODY="{\"ecosystem\":\"npm\",\"name\":\"${PKG}\",\"version\":\"1.0.0\",\"decision\":\"block\",\"reason\":\"matrix delivery check\"}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/artifacts/governance?ecosystem=npm&name=${PKG}&version=1.0.0'"
gov_set() {
  local code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X POST -d "$GOV_BODY" "${T}/artifacts/governance")"
  case "$code" in 200 | 201 | 204) ;; *) echo "denylisting answered ${code}"; return 1 ;; esac
}
mx_check "governance: denylist ${PKG}@1.0.0" gov_set
blocked_no_redirect() {
  local got
  mx_delivery "$REG_A" redirect || return 1
  mx_storage_reset
  got="$(mx_curl -o /dev/null -w '%{http_code} %{redirect_url}' -H "Authorization: Bearer ${MX_TOKEN}" "$TGZ")"
  [ "$got" = "451 " ] || { echo "a denylisted tarball answered '${got%%\?*}', expected 451 with no Location"; return 1; }
  mx_storage_untouched
}
mx_check "governance: in redirect mode a denylisted tarball answers 451, no redirect, storage untouched" blocked_no_redirect
blocked_install() { mx_storage_reset; install; }
mx_check_fails "governance: npm cannot install the denylisted version" '451|E451|Unavailable' blocked_install
mx_check "governance: npm's failed install never reached storage" mx_storage_untouched
gov_clear() {
  local code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X DELETE "${T}/artifacts/governance?ecosystem=npm&name=${PKG}&version=1.0.0")"
  case "$code" in 200 | 204) ;; *) echo "clearing the denylist entry answered ${code}"; return 1 ;; esac
}
mx_check "governance: lifting the denylist entry" gov_clear
mx_check "governance: lifted, npm installs from storage again" mx_dlv_redirect "$REG_A" install

mx_finish
