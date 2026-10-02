#!/usr/bin/env bash
# Hosted publish regressions with real clients where they can reach the
# bug. Needs the enterprise stack and the 1 MiB publish limits stack.sh sets.
# (npm has its own script, npm.sh.)
#   pypi (raw multipart upload, the shape twine sends, then real `pip
#         install` of the wheel): the hosted index is installable by pip; a
#         duplicate upload is 409 and keeps the original file; a 2 MiB
#         upload is 413
#   cargo (raw publish wire format: real cargo pre-checks the sparse index
#         and never sends a duplicate, so it cannot reach that bug): a
#         duplicate is 409 and keeps the original crate; a 2 MiB crate is 413
# No external registries are contacted. Cargo versions cannot be deleted, so
# each run leaves a uniquely named crate on the stack; the isolated stack is
# removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

PY_IMG="python:3-alpine"
mx_pull "$PY_IMG"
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

# ----------------------------------------------------------------- pypi
PYNAME="kurra-matrix-r${RUNID}"
PYMOD="kurra_matrix_r${RUNID}"
WHEEL="${PYMOD}-1.0-py3-none-any.whl"
DI="${PYMOD}-1.0.dist-info"
mkdir -p "$WORK/py/${PYMOD}" "$WORK/py/${DI}"
echo 'VALUE = 1' >"$WORK/py/${PYMOD}/__init__.py"
printf 'Metadata-Version: 2.1\nName: %s\nVersion: 1.0\n' "$PYNAME" >"$WORK/py/${DI}/METADATA"
printf 'Wheel-Version: 1.0\nGenerator: kurra-matrix\nRoot-Is-Purelib: true\nTag: py3-none-any\n' >"$WORK/py/${DI}/WHEEL"
printf '%s/__init__.py,,\n%s/METADATA,,\n%s/WHEEL,,\n%s/RECORD,,\n' "$PYMOD" "$DI" "$DI" "$DI" >"$WORK/py/${DI}/RECORD"
(cd "$WORK/py" && zip -q -r "$WORK/${WHEEL}" "${PYMOD}" "${DI}")
docker cp "$WORK/${WHEEL}" "${MX_CURL_CT}:/tmp/${WHEEL}"
WHEEL_SHA="$(sha256 <"$WORK/${WHEEL}")"
mx_on_exit "mx_api -o /dev/null -X DELETE /api/v1/tenants/${MX_TENANT_ID}/pypi-packages/${PYNAME}/1.0"

pypi_upload() { # FILE-IN-CURL-CONTAINER FILENAME
  mx_curl -o /dev/null -w '%{http_code}' -X POST -u "x:${MX_TOKEN}" \
    -F "name=${PYNAME}" -F "version=1.0" -F "filetype=bdist_wheel" -F "pyversion=py3" \
    -F "content=@$1;filename=$2" "${MX_BASE}/pypi/legacy/"
}
expect_upload() { # EXPECTED FILE FILENAME
  local got
  got="$(pypi_upload "$2" "$3")"
  [ "$got" = "$1" ] || { echo "upload answered ${got}, expected $1"; return 1; }
}
mx_check "pypi: upload of a wheel is accepted (200)" expect_upload 200 "/tmp/${WHEEL}" "$WHEEL"

pip_install() {
  MX_ARGS=(-e PIP_CERT=/kurra-cert.pem -e PIP_DISABLE_PIP_VERSION_CHECK=1 -e PIP_NO_CACHE_DIR=1 -e "KURRA_PW=${MX_TOKEN}")
  mx_client pip "$PY_IMG" sh -c "pip install --no-deps --index-url https://x:\$KURRA_PW@localhost:8080/pypi/simple/ ${PYNAME}==1.0 && python -c 'import ${PYMOD}; assert ${PYMOD}.VALUE == 1'"
}
mx_check "pypi: real pip installs the hosted wheel through /pypi/simple/" pip_install

mx_check "pypi: a duplicate upload is rejected (409)" expect_upload 409 "/tmp/${WHEEL}" "$WHEEL"
same_wheel() {
  [ "$(fetch_sha "${MX_BASE}/pypi/files/${PYNAME}/${WHEEL}" -u "x:${MX_TOKEN}")" = "$WHEEL_SHA" ] \
    || { echo "wheel changed or disappeared after the duplicate upload"; return 1; }
}
mx_check "pypi: the original file is byte-identical after the duplicate upload" same_wheel
mx_check "pypi: a 2 MiB upload is rejected with 413" expect_upload 413 /tmp/big.bin "kurra_matrix_big${RUNID}-1.0-py3-none-any.whl"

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
