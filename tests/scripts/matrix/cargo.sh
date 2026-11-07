#!/usr/bin/env bash
# Cargo against hosted and mirror registries, with real cargo (rust:1-slim, the
# sparse registry protocol and a raw Authorization token) in containers. Each
# run creates two hosted registries and two mirrors (one with an upstream
# credential) of a throwaway fake index whose crate downloads sit on a second
# port: nothing reaches crates.io. The seeded crates-io mirror is pointed at
# the fake for the run and restored at exit. Every cargo command gets its own
# HOME and CARGO_HOME under a temp dir, never the host's.
#   publish/install: cargo publish, cargo add and cargo build from a hosted
#     registry; lockfile sources and config.json carry /cargo/<slug>/; a
#     pinned lockfile builds on a clean CARGO_HOME; a crate that depends on
#     another hosted crate under a rename and a dep: feature round-trips
#   writes: a duplicate publish is refused and keeps the original crate (real
#     cargo and the raw wire); strict mode refuses an unreserved name until it
#     is reserved; yank and yank --undo; owner and search messages
#   removal: an admin removal makes a pinned install fail on a clean cache
#     until the restore route brings it back
#   isolation: the same name in two hosted registries is two crates
#   mirrors: build through a mirror with and without a credential (sent to the
#     index host only, never the download host); a name a hosted registry
#     published is 403 on every mirror, cached copies included; a mirror
#     refuses a publish
#   limits: an oversize publish is 413
#   delivery mode: cargo fetches a hosted crate and a mirrored one without
#     touching storage in proxy mode; in redirect mode the download route
#     answers 307 to a presigned URL (the index and config.json stream), cargo
#     follows it with no Authorization and checks the crate against the
#     index's cksum
# Hosted versions cannot be deleted, so each run leaves uniquely named crates
# on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

RUST_IMG="rust:1-slim"
PY_IMG="python:3-alpine"
mx_pull "$RUST_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-cargo-a-${RUNID}"
SB="mx-cargo-b-${RUNID}"
SM="mx-cargo-m-${RUNID}"
SC="mx-cargo-c-${RUNID}"
PLAIN="mxc${RUNID}-plain"
DEP="mxc${RUNID}-dep"
APP="mxc${RUNID}-app"
YK="mxc${RUNID}-yank"
RM="mxc${RUNID}-rm"
RAW="mxc${RUNID}-raw"
BIG="mxc${RUNID}-big"
STRICT="mxz${RUNID}-strict"
UPN="mxupn${RUNID}"
UPC="mxupc${RUNID}"
SHADOW="mxshadow${RUNID}"
URL_A="${MX_BASE}/cargo/${SA}"
URL_B="${MX_BASE}/cargo/${SB}"
URL_M="${MX_BASE}/cargo/${SM}"
URL_C="${MX_BASE}/cargo/${SC}"

# Fake upstream: an index port and a files port, both reached by kurra through
# the host gateway (allowlisted by stack.sh).
FAKE_CT="kurra-matrix-fakecargo-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-cargo-index.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "$UPN" "$UPC" "$SHADOW" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake index did not start"
curl -sf -o /dev/null -X PUT -d "http://host.docker.internal:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake index"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

# The seeded crates-io mirror points at the public index, which the public-name
# guardrail would probe on every first publish: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="cargo" and .slug=="crates-io") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded crates-io mirror"
REPOINT_BODY="{\"upstream_url\":\"${UPSTREAM_URL}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "$REPOINT_BODY" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded crates-io mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://index.crates.io\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-cargo-cred-${RUNID}\",\"scheme\":\"raw\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"cargo\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"cargo\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"cargo\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"cargo\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "mxc${RUNID}-*")" = 201 ] || fail_setup "reserve mxc${RUNID}-*"
# Registry B publishes names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
# SHADOW is served by the mirrors' upstream, so publishing it needs the override.
OVERRIDE_BODY="{\"ecosystem\":\"cargo\",\"name\":\"${SHADOW}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=cargo&name=${SHADOW}'"

mkdir -p "$WORK/home" "$WORK/cargo-home" "$WORK/target"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

# ----------------------------------------------------------------- helpers
CHOME=main
CARGO_TOKEN="$MX_TOKEN"
# cargo_run CMD: run `sh -c CMD` in a rust container with its own HOME and
# CARGO_HOME; /work is the shared temp dir. The four registries are configured
# through the environment (index URL and raw token), as cargo documents.
cargo_run() {
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -w /work -e HOME=/work/home
    -e "CARGO_HOME=/work/cargo-home/${CHOME}" -e CARGO_TARGET_DIR=/work/target
    -e CARGO_HTTP_CAINFO=/kurra-cert.pem -e CARGO_TERM_COLOR=never -e CARGO_TERM_PROGRESS_WHEN=never
    -e "CARGO_REGISTRIES_MXA_INDEX=sparse+${URL_A}/" -e "CARGO_REGISTRIES_MXB_INDEX=sparse+${URL_B}/"
    -e "CARGO_REGISTRIES_MXM_INDEX=sparse+${URL_M}/" -e "CARGO_REGISTRIES_MXC_INDEX=sparse+${URL_C}/"
    -e "CARGO_REGISTRIES_MXA_TOKEN=${CARGO_TOKEN}" -e "CARGO_REGISTRIES_MXB_TOKEN=${CARGO_TOKEN}"
    -e "CARGO_REGISTRIES_MXM_TOKEN=${CARGO_TOKEN}" -e "CARGO_REGISTRIES_MXC_TOKEN=${CARGO_TOKEN}"
    -e CARGO_REGISTRIES_MXA_CREDENTIAL_PROVIDER=cargo:token -e CARGO_REGISTRIES_MXB_CREDENTIAL_PROVIDER=cargo:token
    -e CARGO_REGISTRIES_MXM_CREDENTIAL_PROVIDER=cargo:token -e CARGO_REGISTRIES_MXC_CREDENTIAL_PROVIDER=cargo:token)
  mx_client cargo "$RUST_IMG" sh -c "$1"
}
clean_home() { CHOME="clean-$1"; rm -rf "${WORK:?}/cargo-home/${CHOME}"; } # NAME: a CARGO_HOME with no cached crates

# mkcrate DIR NAME VERSION [EXTRA-TOML [LIB-BODY]]: a small library crate.
mkcrate() {
  mkdir -p "$WORK/$1/src"
  printf '[package]\nname = "%s"\nversion = "%s"\nedition = "2021"\ndescription = "matrix"\nlicense = "MIT"\n%b\n' \
    "$2" "$3" "${4:-}" >"$WORK/$1/Cargo.toml"
  local lib="${5:-}"
  [ -n "$lib" ] || lib="pub fn value() -> &'static str { \"$2@$3\" }"
  printf '%s\n' "$lib" >"$WORK/$1/src/lib.rs"
}
publish() { # DIR NAME VERSION REGISTRY [EXTRA-TOML [LIB-BODY]]
  mkcrate "$1" "$2" "$3" "${5:-}" "${6:-}"
  cargo_run "cd $1 && cargo publish --registry $4 --allow-dirty"
}
# consumer DIR DEPENDENCY-LINES MAIN-BODY: a binary crate using the dependencies.
consumer() {
  rm -rf "${WORK:?}/$1"
  mkdir -p "$WORK/$1/src"
  printf '[package]\nname = "consumer"\nversion = "0.1.0"\nedition = "2021"\n\n[dependencies]\n%b\n' "$2" >"$WORK/$1/Cargo.toml"
  printf 'fn main() {\n    %s\n}\n' "$3" >"$WORK/$1/src/main.rs"
}
dep_line() { printf '%s = { package = "%s", version = "%s", registry = "%s" }\n' "$1" "$2" "$3" "$4"; } # ALIAS PACKAGE REQ REGISTRY
run_consumer() { cargo_run "cd $1 && cargo run -q"; }
lock_source() { # DIR URL: the lockfile records the registry under /cargo/<slug>/
  grep -q "source = \"sparse+$2/\"" "$WORK/$1/Cargo.lock" || {
    echo "Cargo.lock has no source sparse+$2/:"
    grep source "$WORK/$1/Cargo.lock" || true
    return 1
  }
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
download() { mx_curl -f -H "Authorization: ${MX_TOKEN}" "$1/api/v1/crates/$2/$3/download"; } # URL NAME VERSION
download_sha() { download "$@" | sha256; }
index_path() { # NAME: the sparse index path of a crate name
  local n
  n="$(printf '%s' "$1" | tr 'A-Z' 'a-z')"
  case "${#n}" in
    1) echo "1/$n" ;;
    2) echo "2/$n" ;;
    3) echo "3/${n:0:1}/$n" ;;
    *) echo "${n:0:2}/${n:2:2}/$n" ;;
  esac
}
index_lines() { mx_curl -f -H "Authorization: ${MX_TOKEN}" "$1/$(index_path "$2")"; } # URL NAME
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
http() { mx_status "$1" -H "Authorization: ${MX_TOKEN}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status

# --------------------------------------------------------------- versions
mx_check "cargo client (rust:1-slim)" expect_output '^cargo 1\.' cargo_run "cargo --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "cargo") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "two hosted registries and two mirrors exist through the admin API" registries_listed
wrong_token() {
  consumer c-bad "$(dep_line plain "$PLAIN" 1 mxa)" ''
  CHOME=bad CARGO_TOKEN=not-a-token cargo_run "cd c-bad && cargo fetch"
}
mx_check_fails "a wrong token is rejected" '401|unauthorized|authentication' wrong_token

# --------------------------------------------- hosted registry A: publish
config_prefix() {
  local cfg
  cfg="$(mx_curl -f -H "Authorization: ${MX_TOKEN}" "${URL_A}/config.json")"
  printf '%s' "$cfg" | jq -e --arg u "$URL_A" '(.dl | startswith($u + "/")) and (.api | startswith($u)) and .["auth-required"] == true' >/dev/null \
    || { echo "config.json: $cfg"; return 1; }
}
mx_check "config.json points dl and api under /cargo/<slug>/ and requires auth" config_prefix
mx_check "cargo publish a crate (1.0.0)" publish p-plain1 "$PLAIN" 1.0.0 mxa
mx_check "cargo publish a second version (1.1.0)" publish p-plain2 "$PLAIN" 1.1.0 mxa
index_has_versions() { index_lines "$URL_A" "$PLAIN" | jq -s -e 'map(.vers) == ["1.0.0","1.1.0"] and all(.yanked == false)' >/dev/null; }
mx_check "the sparse index lists both versions, oldest first" index_has_versions
ORIG_SHA="$(download_sha "$URL_A" "$PLAIN" 1.0.0 2>/dev/null || true)"
cksum_matches() { [ -n "$ORIG_SHA" ] && [ "$(index_lines "$URL_A" "$PLAIN" | head -n 1 | jq -r .cksum)" = "$ORIG_SHA" ]; }
mx_check "the crate downloads and its sha256 equals the index cksum" cksum_matches

add_and_build() { # DIR REGISTRY URL
  consumer "$1" "" 'println!("{}", plain::value());'
  cargo_run "cd $1 && cargo add ${PLAIN}@=1.0.0 --registry $2 --rename plain" || return 1
  [ "$(run_consumer "$1")" = "${PLAIN}@1.0.0" ] || { echo "unexpected program output"; return 1; }
  lock_source "$1" "$3"
}
mx_check "cargo add from the hosted registry, then build: the lockfile source is under /cargo/<slug>/" add_and_build c-add mxa "$URL_A"
pinned_clean() { clean_home "$1"; cargo_run "cd $2 && cargo build --locked"; } # NAME DIR
mx_check "a pinned lockfile builds on a clean CARGO_HOME" pinned_clean pin1 c-add
cargo_search_hosted() { cargo_run "cd c-add && cargo search ${PLAIN} --registry mxa"; }
mx_check_fails "cargo search against a hosted registry prints the unsupported message" 'not supported|501' cargo_search_hosted
owner_list() { cargo_run "cd c-add && cargo owner --list ${PLAIN} --registry mxa"; }
mx_check "cargo owner --list answers for a crate the registry has" expect_output '.+' owner_list
owner_add() { cargo_run "cd c-add && cargo owner --add kurra-matrix-someone ${PLAIN} --registry mxa"; }
mx_check_fails "cargo owner --add prints the unsupported message" 'not supported|501' owner_add
mx_check "the owner command changed nothing: both versions are still listed" index_has_versions

# ------------------------------------------------- rename and dep: feature
mx_check "publish the dependency crate" publish p-dep "$DEP" 1.0.0 mxa
APP_TOML="\n[dependencies]\nrenamed = { package = \"${DEP}\", version = \"1\", registry = \"mxa\", optional = true }\n\n[features]\nextra = [\"dep:renamed\"]\n"
APP_LIB="pub fn base() -> &'static str { \"app\" }
#[cfg(feature = \"extra\")]
pub fn dep() -> &'static str { renamed::value() }"
mx_check "publish a crate that renames a hosted dependency behind a dep: feature" publish p-app "$APP" 1.0.0 mxa "$APP_TOML" "$APP_LIB"
rename_index() {
  index_lines "$URL_A" "$APP" | jq -s -e --arg d "$DEP" '.[0] | .v == 2 and .features2.extra == ["dep:renamed"]
    and (.deps | length == 1) and .deps[0].name == "renamed" and .deps[0].package == $d and .deps[0].optional == true
    and .deps[0].req == "^1"' >/dev/null \
    || { index_lines "$URL_A" "$APP"; return 1; }
}
mx_check "the index line names the rename the way cargo reads it (name renamed, package the real crate)" rename_index
rename_build() {
  consumer c-rename 'appcrate = { package = "'"${APP}"'", version = "1", registry = "mxa", features = ["extra"] }' \
    'println!("{} {}", appcrate::base(), appcrate::dep());'
  [ "$(run_consumer c-rename)" = "app ${DEP}@1.0.0" ] || { echo "unexpected output: $(run_consumer c-rename)"; return 1; }
  lock_source c-rename "$URL_A" && grep -q "name = \"${DEP}\"" "$WORK/c-rename/Cargo.lock"
}
mx_check "a consumer builds the renamed dependency through the registry" rename_build
mx_check "the renamed round trip also builds on a clean CARGO_HOME with the lockfile" pinned_clean pin2 c-rename

# --------------------------------------------------------- duplicate publish
mx_check_fails "cargo publish of the same version again is refused" 'already exists|already uploaded|409' \
  publish p-plain1 "$PLAIN" 1.0.0 mxa
same_crate() { [ "$(download_sha "$URL_A" "$PLAIN" 1.0.0)" = "$ORIG_SHA" ] || { echo "crate changed after the duplicate"; return 1; }; }
mx_check "the original crate is byte-identical after the duplicate publish" same_crate

u32le() { # N: four little-endian bytes
  local n="$1"
  printf "$(printf '\\%03o\\%03o\\%03o\\%03o' $((n & 255)) $(((n >> 8) & 255)) $(((n >> 16) & 255)) $(((n >> 24) & 255)))"
}
# raw_body OUT NAME VERSION CRATEFILE: <u32 len><json meta><u32 len><crate>
raw_body() {
  local meta size
  meta="{\"name\":\"$2\",\"vers\":\"$3\",\"deps\":[]}"
  size="$(wc -c <"$4" | tr -d ' ')"
  {
    u32le "${#meta}"
    printf '%s' "$meta"
    u32le "$size"
    cat "$4"
  } >"$1"
}
raw_publish() { # EXPECTED BODYFILE: PUT the body into registry A from the namespace
  local got
  docker cp "$WORK/$2" "${MX_CURL_CT}:/tmp/$2"
  got="$(mx_curl -o /dev/null -w '%{http_code}' -X PUT -H "Authorization: ${MX_TOKEN}" --data-binary "@/tmp/$2" "${URL_A}/api/v1/crates/new")"
  [ "$got" = "$1" ] || { echo "raw publish answered ${got}, expected $1"; return 1; }
}
echo "kurra matrix crate payload" >"$WORK/raw1.crate"
echo "kurra matrix different payload" >"$WORK/raw2.crate"
raw_body "$WORK/raw1.body" "$RAW" 1.0.0 "$WORK/raw1.crate"
raw_body "$WORK/raw2.body" "$RAW" 1.0.0 "$WORK/raw2.crate"
RAW_SHA="$(sha256 <"$WORK/raw1.crate")"
mx_check "raw wire: publish is accepted (200)" raw_publish 200 raw1.body
mx_check "raw wire: the same bytes again are rejected (409)" raw_publish 409 raw1.body
mx_check "raw wire: different bytes for the same version are rejected (409)" raw_publish 409 raw2.body
raw_same() { [ "$(download_sha "$URL_A" "$RAW" 1.0.0)" = "$RAW_SHA" ] || { echo "raw crate changed or disappeared"; return 1; }; }
mx_check "raw wire: the original crate is byte-identical after both duplicates" raw_same
mx_check "a crate the registry does not have is a 404, not a fetch from crates.io" http 404 "${URL_A}/se/rd/serde"

# ------------------------------------------------------------- strict mode
mx_check_fails "strict mode refuses a name no reservation covers (the message cargo prints)" 'strict mode|reserv' \
  publish p-strict "$STRICT" 1.0.0 mxa
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  publish p-strict "$STRICT" 1.0.0 mxa && index_lines "$URL_A" "$STRICT" | grep -q '"vers":"1.0.0"'
}
mx_check "after reserving the name, the strict-mode publish succeeds" add_strict_reservation

# ------------------------------------------------------------- yank / unyank
mx_check "publish the crate used for yank (1.0.0)" publish p-yk1 "$YK" 1.0.0 mxa
mx_check "publish the crate used for yank (1.1.0)" publish p-yk2 "$YK" 1.1.0 mxa
consumer c-yank-pin "$(dep_line yk "$YK" '=1.0.0' mxa)" 'println!("{}", yk::value());'
mx_check "build a project pinned to the version that will be yanked" run_consumer c-yank-pin
yanked_flag() { index_lines "$URL_A" "$YK" | jq -s -r --arg v "$1" '.[] | select(.vers == $v) | .yanked'; } # VERSION
mx_check "cargo yank flags the version" cargo_run "cd c-yank-pin && cargo yank ${YK}@1.0.0 --registry mxa"
yank_in_index() { [ "$(yanked_flag 1.0.0)" = true ] && [ "$(yanked_flag 1.1.0)" = false ]; }
mx_check "the index line is yanked for that version only" yank_in_index
yank_still_downloads() { download "$URL_A" "$YK" 1.0.0 >/dev/null; }
mx_check "a yanked version stays downloadable" yank_still_downloads
fresh_yanked() { consumer c-yank-new "$(dep_line yk "$YK" '=1.0.0' mxa)" 'println!("{}", yk::value());'; run_consumer c-yank-new; }
mx_check_fails "a new resolution cannot select the yanked version" 'yanked|failed to select|no matching' fresh_yanked
mx_check "a pinned lockfile still builds the yanked version on a clean CARGO_HOME" pinned_clean yank1 c-yank-pin
mx_check "cargo yank --undo clears the flag" cargo_run "cd c-yank-pin && cargo yank ${YK}@1.0.0 --registry mxa --undo"
unyanked_in_index() { [ "$(yanked_flag 1.0.0)" = false ]; }
mx_check "the index line is no longer yanked" unyanked_in_index
undo_fresh() { consumer c-yank-undo "$(dep_line yk "$YK" '=1.0.0' mxa)" 'println!("{}", yk::value());'; [ "$(run_consumer c-yank-undo)" = "${YK}@1.0.0" ]; }
mx_check "after the undo a new resolution selects the version again" undo_fresh

# ----------------------------------------------------------- remove / restore
mx_check "publish the crate used for removal (1.0.0)" publish p-rm1 "$RM" 1.0.0 mxa
mx_check "publish the crate used for removal (1.1.0)" publish p-rm2 "$RM" 1.1.0 mxa
consumer c-rm "$(dep_line rm "$RM" '=1.0.0' mxa)" 'println!("{}", rm::value());'
mx_check "build a project pinned to the version that will be removed" run_consumer c-rm
pinned_fetch() { clean_home "$1"; cargo_run "cd c-rm && cargo fetch --locked"; } # NAME
remove_rm() { [ "$(admin DELETE "${T}/registries/${REG_A}/cargo-crates/${RM}/1.0.0")" = 200 ]; }
mx_check "admin removal of the version answers 200" remove_rm
removed_download() { http 404 "${URL_A}/api/v1/crates/${RM}/1.0.0/download"; }
mx_check "the removed version's download is a 404" removed_download
mx_check_fails "a pinned lockfile install of the removed version fails on a clean cache and says why" 'removed by an administrator|404' pinned_fetch rm1
removed_listed() { [ "$(index_lines "$URL_A" "$RM" | jq -s -r '.[] | select(.vers == "1.0.0") | .yanked')" = true ]; }
mx_check "the removed version stays in the index, yanked, so resolvers stop selecting it" removed_listed
restore_rm() { [ "$(admin POST "${T}/registries/${REG_A}/cargo-crates/${RM}/1.0.0/restore" '{"reason":"matrix"}')" = 200 ]; }
mx_check "the admin restore route restores the version" restore_rm
pinned_fetch_ok() { pinned_fetch rm2 >/dev/null; }
mx_check "after the restore the pinned lockfile install works on a clean cache" pinned_fetch_ok
restored_not_yanked() { [ "$(index_lines "$URL_A" "$RM" | jq -s -r '.[] | select(.vers == "1.0.0") | .yanked')" = false ]; }
mx_check "the restored version is no longer yanked in the index" restored_not_yanked

# ------------------------------------------------- independent hosted names
mx_check "publish the same crate name to hosted registry B (2.0.0)" publish p-plainb "$PLAIN" 2.0.0 mxb
independent() {
  local a b
  a="$(index_lines "$URL_A" "$PLAIN" | jq -s -c 'map(.vers)')"
  b="$(index_lines "$URL_B" "$PLAIN" | jq -s -c 'map(.vers)')"
  [ "$b" = '["2.0.0"]' ] || { echo "B lists: $b"; return 1; }
  [ "$a" = '["1.0.0","1.1.0"]' ] || { echo "A lists: $a"; return 1; }
}
mx_check "the same name in two hosted registries is two independent crates" independent
b_build() {
  consumer c-b "$(dep_line plain "$PLAIN" 2 mxb)" 'println!("{}", plain::value());'
  [ "$(run_consumer c-b)" = "${PLAIN}@2.0.0" ] && lock_source c-b "$URL_B"
}
mx_check "a project built from registry B gets B's version and records B's address" b_build

# ------------------------------------------------------------------- mirror
mirror_build_n() {
  consumer c-mn 'up = { package = "'"${UPN}"'", version = "1", registry = "mxm" }' 'println!("{}", up::value());'
  [ "$(run_consumer c-mn)" = upstream ] && lock_source c-mn "$URL_M"
}
mirror_build_c() {
  consumer c-mc 'up = { package = "'"${UPC}"'", version = "1", registry = "mxc" }' 'println!("{}", up::value());'
  [ "$(run_consumer c-mc)" = upstream ] && lock_source c-mc "$URL_C"
}
mx_check "cargo build through the mirror without a credential, lockfile under /cargo/<mirror>/" mirror_build_n
mx_check "cargo build through the mirror with an upstream credential" mirror_build_c
mirror_config() {
  mx_curl -f -H "Authorization: ${MX_TOKEN}" "${URL_M}/config.json" | jq -e --arg u "$URL_M" '(.dl | startswith($u + "/")) and (.api | startswith($u)) and .["auth-required"] == true' >/dev/null
}
mx_check "the mirror's config.json is rewritten to its own address" mirror_config
no_auth_seen() { ! fake_requests | jq -r '.[]' | grep "/$(index_path "$UPN")\|/dl/${UPN}/" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the fake no Authorization header" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -q "^GET /$(index_path "$UPC") auth=yes" || { echo "the index request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /dl/${UPC}/1.0.0 auth=no" || { echo "the download request is missing or authorised:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep '^GET /dl/' | grep -q 'auth=yes' || { echo "the credential reached the download host:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the index host and never to the download host" credential_seen
mirror_publish_refused() { publish p-mirror "$PLAIN" 3.0.0 mxm; }
mx_check_fails "the mirror refuses a publish" '405|403|not allowed|read-only|mirror' mirror_publish_refused

# ------------------------------------------------------- ever-hosted deny
cache_shadow() {
  consumer c-sh-pre 'sh = { package = "'"${SHADOW}"'", version = "1", registry = "mxm" }' 'println!("{}", sh::value());'
  [ "$(run_consumer c-sh-pre)" = upstream ]
}
mx_check "the mirror serves, and caches, a public name before a hosted registry publishes it" cache_shadow
mx_check "publish that name to hosted registry B (override recorded)" publish p-shadow "$SHADOW" 1.0.0 mxb
shadow_denied() {
  local slug base
  for slug in "$SM" "$SC" crates-io; do
    base="${MX_BASE}/cargo/${slug}"
    http 403 "${base}/$(index_path "$SHADOW")" || return 1
    http 403 "${base}/api/v1/crates/${SHADOW}/1.0.0/download" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry published: index and cached download" shadow_denied
shadow_cargo() {
  clean_home shadow
  consumer c-sh-post 'sh = { package = "'"${SHADOW}"'", version = "1", registry = "mxm" }' 'println!("{}", sh::value());'
  cargo_run "cd c-sh-post && cargo fetch"
}
mx_check_fails "cargo through the mirror stops with the reservation message for that name" 'reserved by a hosted registry|403' shadow_cargo

# -------------------------------------------------------------- oversize
big_publish() {
  mkcrate p-big "$BIG" 1.0.0
  cp "$WORK/big.bin" "$WORK/p-big/blob.bin"
  cargo_run "cd p-big && cargo publish --registry mxa --allow-dirty --no-verify"
}
mx_check_fails "cargo publish of a ~2 MiB crate is rejected with 413 (the stack sets 1 MiB)" '413|too large|Payload' big_publish
mx_check "the rejected oversize crate was not stored (404)" http 404 "${URL_A}/$(index_path "$BIG")"

# ================================================================ delivery mode
# Hosted registry A (PLAIN 1.0.0, ORIG_SHA; c-add is its locked consumer) and
# the mirror (UPN 1.0.0; c-mn is its locked consumer).
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="${URL_A}/api/v1/crates/${PLAIN}/1.0.0/download"
DLV_MIRROR_URL="${URL_M}/api/v1/crates/${UPN}/1.0.0/download"
DLV_UPSTREAM_SHA="$(curl -sfL "http://localhost:${FILES_PORT}/dl/${UPN}/1.0.0" | sha256)"
dl_known() { [ -n "$ORIG_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the reference hashes are known" dl_known

# dl_fetch DIR: cargo fetches the locked crates into an empty CARGO_HOME.
dl_fetch() {
  clean_home "dl$RANDOM$RANDOM"
  cargo_run "cd $1 && cargo fetch --locked" || return 1
  find "$WORK/cargo-home/${CHOME}/registry/cache" -name '*.crate' 2>/dev/null | grep -q . || { echo "no crate was downloaded"; return 1; }
}
mx_check "delivery proxy: cargo fetches a hosted crate, storage untouched" mx_dlv_proxy "$REG_A" dl_fetch c-add
mx_check "delivery proxy: cargo fetches through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_fetch c-mn
mx_check "delivery redirect: the hosted crate answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's crate answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_TOKEN}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "${URL_A}/config.json" && http 200 "${URL_A}/$(index_path "$PLAIN")" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: config.json and the index stream (200) and an unauthenticated download is 401" dl_streams
mx_check "delivery redirect: the hosted crate's bytes through the redirect are what was published" mx_dlv_bytes "$ORIG_SHA" -H "Authorization: ${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's crate bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_TOKEN}" "$DLV_MIRROR_URL"
mx_check "delivery redirect: cargo fetches a hosted crate from storage (cksum verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_fetch c-add
mx_check "delivery redirect: cargo fetches through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_fetch c-mn

# ============================================================ blocked versions
# A manually blocked version stays in the console, its download is refused with
# 451, and the sparse index marks it yanked so a resolver skips it.
BLK="mxc${RUNID}-blk"
mx_on_exit "mx_unblock cargo true '${BLK}' 1.1.0"
publish p-blk1 "$BLK" 1.0.0 mxa >/dev/null 2>&1 || fail_setup "publish ${BLK} 1.0.0"
publish p-blk2 "$BLK" 1.1.0 mxa >/dev/null 2>&1 || fail_setup "publish ${BLK} 1.1.0"
blk_resolves() { # NAME REQ WANT: a fresh resolution of REQ picks WANT
  clean_home "$1"
  consumer "c-blk-$1" "$(dep_line bk "$BLK" "$2" mxa)" 'println!("{}", bk::value());'
  [ "$(run_consumer "c-blk-$1")" = "${BLK}@$3" ] || { echo "did not build ${BLK}@$3"; return 1; }
}
mx_check "blocked: a requirement of 1 resolves to 1.1.0 before the block" blk_resolves pre 1 1.1.0
blk_set() { [ "$(mx_block cargo true "$BLK" 1.1.0)" = 201 ]; }
blk_clear() { [ "$(mx_unblock cargo true "$BLK" 1.1.0)" = 204 ]; }
mx_check "blocked: block 1.1.0" blk_set
mx_check "blocked: a requirement of 1 now resolves to 1.0.0" blk_resolves mid 1 1.0.0
blk_pin() { clean_home pin; consumer c-blk-pin "$(dep_line bk "$BLK" '=1.1.0' mxa)" 'println!("{}", bk::value());'; run_consumer c-blk-pin; }
mx_check_fails "blocked: an exact requirement on 1.1.0 fails as yanked" 'yanked' blk_pin
blk_download() { mx_status 451 -H "Authorization: ${MX_TOKEN}" "${URL_A}/api/v1/crates/${BLK}/1.1.0/download"; }
mx_check "blocked: the crate download is 451" blk_download
blk_download_body() { mx_curl -H "Authorization: ${MX_TOKEN}" "${URL_A}/api/v1/crates/${BLK}/1.1.0/download" | grep -q "$MX_BLOCK_REASON"; }
mx_check "blocked: the 451 body carries the reason" blk_download_body
blk_index() { [ "$(yanked_flag_of "$BLK" 1.1.0)" = true ] && [ "$(yanked_flag_of "$BLK" 1.0.0)" = false ]; }
yanked_flag_of() { index_lines "$URL_A" "$1" | jq -s -r --arg v "$2" '.[] | select(.vers == $v) | .yanked'; } # NAME VERSION
mx_check "blocked: the sparse index marks 1.1.0 yanked and 1.0.0 not" blk_index
mx_check "blocked: unblock 1.1.0" blk_clear
mx_check "blocked: after the unblock a requirement of 1 resolves to 1.1.0 again" blk_resolves post 1 1.1.0

# The mirror's crate is overridden apart from a hosted one; its only version is
# yanked in the sparse index.
mx_on_exit "mx_unblock cargo false '${UPN}' 1.0.0"
mblk_set() { [ "$(mx_block cargo false "$UPN" 1.0.0)" = 201 ]; }
mblk_clear() { [ "$(mx_unblock cargo false "$UPN" 1.0.0)" = 204 ]; }
mblk_build() { # NAME REQ
  clean_home "$1"
  consumer "c-mblk-$1" "$(dep_line up "$UPN" "$2" mxm)" 'println!("{}", up::value());'
  run_consumer "c-mblk-$1"
}
mx_check "blocked mirror: block the upstream crate's 1.0.0" mblk_set
mblk_index() { [ "$(index_lines "$URL_M" "$UPN" | jq -s -r '.[] | select(.vers == "1.0.0") | .yanked')" = true ]; }
mx_check "blocked mirror: the sparse index marks 1.0.0 yanked" mblk_index
mx_check_fails "blocked mirror: resolving the crate fails as yanked" 'yanked' mblk_build mid 1
mblk_download() { mx_status 451 -H "Authorization: ${MX_TOKEN}" "${URL_M}/api/v1/crates/${UPN}/1.0.0/download"; }
mx_check "blocked mirror: the crate download is 451" mblk_download
mblk_download_body() { mx_curl -H "Authorization: ${MX_TOKEN}" "${URL_M}/api/v1/crates/${UPN}/1.0.0/download" | grep -q "$MX_BLOCK_REASON"; }
mx_check "blocked mirror: the 451 body carries the reason" mblk_download_body
mx_check "blocked mirror: unblock 1.0.0" mblk_clear
mx_check "blocked mirror: after the unblock the crate builds through the mirror again" mblk_build post 1

mx_finish
