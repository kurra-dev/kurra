#!/usr/bin/env bash
# Hosted cargo publish regressions. Needs the enterprise stack and the 1 MiB
# publish limits stack.sh sets. (npm and PyPI have their own scripts,
# npm.sh and pypi.sh.)
#   cargo (raw publish wire format: real cargo pre-checks the sparse index
#         and never sends a duplicate, so it cannot reach that bug): a
#         duplicate is 409 and keeps the original crate; a 2 MiB crate is 413
# No external registries are contacted. Cargo versions cannot be deleted, so
# each run leaves a uniquely named crate on the stack; the isolated stack is
# removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null
docker cp "$WORK/big.bin" "${MX_CURL_CT}:/tmp/big.bin"

sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
# fetch_sha URL [CURL_ARGS...]: sha256 of the response body, fetched in the namespace.
fetch_sha() {
  local url="$1"
  shift
  mx_curl -f "$@" "$url" | sha256
}

# ---------------------------------------------------------------- cargo
CR="kurramx${RUNID}"
CR_INDEX="${CR:0:2}/${CR:2:2}/${CR}"
u32le() { # N: four little-endian bytes
  local n="$1"
  printf "$(printf '\\%03o\\%03o\\%03o\\%03o' $((n & 255)) $(((n >> 8) & 255)) $(((n >> 16) & 255)) $(((n >> 24) & 255)))"
}
# cargo_body OUT CRATEFILE: <u32 len><json meta><u32 len><crate>
cargo_body() {
  local meta size
  meta="{\"name\":\"${CR}\",\"vers\":\"1.0.0\",\"deps\":[]}"
  size="$(wc -c <"$2" | tr -d ' ')"
  {
    u32le "${#meta}"
    printf '%s' "$meta"
    u32le "$size"
    cat "$2"
  } >"$1"
}
echo "kurra matrix crate payload" >"$WORK/crate.bin"
cargo_body "$WORK/publish.body" "$WORK/crate.bin"
cargo_body "$WORK/big.body" "$WORK/big.bin"
docker cp "$WORK/publish.body" "${MX_CURL_CT}:/tmp/publish.body"
docker cp "$WORK/big.body" "${MX_CURL_CT}:/tmp/big.body"
CRATE_SHA="$(sha256 <"$WORK/crate.bin")"

cargo_publish() { # EXPECTED BODY
  local got
  got="$(mx_curl -o /dev/null -w '%{http_code}' -X PUT -H "Authorization: ${MX_TOKEN}" --data-binary "@$2" \
    "${MX_BASE}/cargo/api/v1/crates/new")"
  [ "$got" = "$1" ] || { echo "publish answered ${got}, expected $1"; return 1; }
}
mx_check "cargo: publish is accepted (200)" cargo_publish 200 /tmp/publish.body
mx_check "cargo: a duplicate publish is rejected (409)" cargo_publish 409 /tmp/publish.body
same_crate() {
  [ "$(fetch_sha "${MX_BASE}/cargo/api/v1/crates/${CR}/1.0.0/download" -H "Authorization: ${MX_TOKEN}")" = "$CRATE_SHA" ] \
    || { echo "crate changed or disappeared after the duplicate publish"; return 1; }
}
mx_check "cargo: the original crate is byte-identical after the duplicate publish" same_crate
mx_check "cargo: the sparse index still lists the version" bash -c \
  "docker exec ${MX_CURL_CT} curl -sf --cacert /kurra-cert.pem -H 'Authorization: ${MX_TOKEN}' ${MX_BASE}/cargo/${CR_INDEX} | grep -q '\"vers\":\"1.0.0\"'"
mx_check "cargo: a 2 MiB crate is rejected with 413" cargo_publish 413 /tmp/big.body

mx_finish
