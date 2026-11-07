#!/usr/bin/env bash
# Composer against hosted and mirror registries, with the real Composer 2
# client (the composer:2 image; packages.json, the p2 metadata-url, Basic
# credentials) in containers. Each run creates two hosted registries and two
# mirrors (one with an upstream credential) of a throwaway fake repository:
# nothing reaches Packagist. The seeded packagist mirror is pointed at the fake
# for the run and restored at exit. Every command gets its own HOME, Composer
# home and cache under a temp dir, never the host's.
#   publish/install: an admin API upload, composer install and a pinned lock;
#     packages.json and the lockfile's dist URLs carry /composer/<slug>/; the
#     stored zip equals the bytes composer archive made; a pinned lock installs
#     on a clean cache; a package depending on another hosted package resolves
#   writes: a duplicate upload is refused and keeps the original zip; a dev
#     branch uploaded again supersedes the earlier upload, which a lock still
#     installs; strict mode refuses an unreserved vendor until it is reserved;
#     the repository routes refuse writes
#   abandoned: the one Composer convention for steering users away; Composer
#     warns and still installs, and the flag clears again
#   removal: an admin removal makes the pinned install fail until the restore
#     route brings it back; a package whose every version is removed answers an
#     empty list and never falls through to the next repository
#   isolation: the same name in two hosted registries is two packages
#   mirrors: composer install through a mirror with and without a credential
#     (sent to the upstream's own host only, never a second host, and never the
#     client's own token); a name a hosted registry published is 403 on every
#     mirror, cached copies included; a mirror refuses uploads and writes
#   limits: an oversize upload is 413
#   delivery mode: composer installs a hosted dist and a mirrored one without
#     touching storage in proxy mode; in redirect mode the dist archive
#     answers 307 to a presigned URL (packages.json and p2 stream), composer
#     follows it with no Authorization and checks the archive's shasum
# A removed release can never be uploaded again, so each run leaves uniquely
# named packages on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

COMPOSER_IMG="composer:2"
PY_IMG="python:3-alpine"
mx_pull "$COMPOSER_IMG"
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
SA="mx-cmp-a-${RUNID}"
SB="mx-cmp-b-${RUNID}"
SM="mx-cmp-m-${RUNID}"
SC="mx-cmp-c-${RUNID}"
VA="mxv${RUNID}"
PLAIN="${VA}/plain"
DEP="${VA}/dep"
APP="${VA}/app"
ABAN="${VA}/aban"
RMP="${VA}/rm"
GONE="${VA}/gone"
DEVP="${VA}/devpkg"
BIG="${VA}/big"
STRICT="mxz${RUNID}/strict"
UPN="mxup${RUNID}/n"
UPC="mxup${RUNID}/c"
UPF="mxup${RUNID}/far"
SHADOW="mxshadow${RUNID}/pub"
URL_A="${MX_BASE}/composer/${SA}"
URL_B="${MX_BASE}/composer/${SB}"
URL_M="${MX_BASE}/composer/${SM}"
URL_C="${MX_BASE}/composer/${SC}"
UPSTREAM_CRED_AUTH="Basic $(printf 'matrix:matrix-upstream-secret' | base64 | tr -d '\n')"

# Fake upstream and a second host for the far package's archive, both
# reached by kurra through the host gateway (allowlisted by stack.sh).
start_fake() { # NAME DISTBASE PACKAGE=where... -> host port
  local ct="kurra-matrix-fakecmp-$1-${MX_RUN}" base="$2"
  shift 2
  docker run -d --name "$ct" --label "kurra-matrix=${MX_RUN}" -p 8080 \
    -v "${PWD}/tests/scripts/matrix/files/fake-composer-repo.py:/fake.py:ro" \
    "$PY_IMG" python /fake.py 8080 "$base" "$@" >/dev/null
  docker port "$ct" 8080/tcp | head -n 1 | awk -F: '{print $NF}'
}
wait_fake() { # PORT
  local _
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    curl -sf -o /dev/null "http://localhost:$1/__requests" && return 0
    sleep 0.5
  done
  return 1
}
FAR_PORT="$(start_fake far - "${UPN}=own" "${UPC}=own" "${UPF}=own" "${SHADOW}=own")"
FAKE_PORT="$(start_fake repo "http://host.docker.internal:${FAR_PORT}" "${UPN}=own" "${UPC}=own" "${UPF}=far" "${SHADOW}=own")"
wait_fake "$FAR_PORT" || fail_setup "fake far host did not start"
wait_fake "$FAKE_PORT" || fail_setup "fake composer repository did not start"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests" | jq -r '.[]'; }
far_requests() { curl -sf "http://localhost:${FAR_PORT}/__requests" | jq -r '.[]'; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

# The seeded packagist mirror points at the public repository, which the
# public-name guardrail would probe on every first upload: point it at the
# fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="composer" and .slug=="packagist") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded packagist mirror"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "{\"upstream_url\":\"${UPSTREAM_URL}\"}" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded packagist mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://repo.packagist.org\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-cmp-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"composer\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"composer\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"composer\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"composer\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$VA")" = 201 ] || fail_setup "reserve vendor ${VA}"
# Registry B uploads names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"

mkdir -p "$WORK/home" "$WORK/zips"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

# ----------------------------------------------------------------- helpers
CACHE=main
AUTH_TOKEN="$MX_TOKEN"
# composer_run CMD: run `sh -c CMD` in a composer container with its own HOME,
# Composer home and cache; /work is the shared temp dir.
composer_run() {
  local auth
  auth="$(jq -cn --arg t "$AUTH_TOKEN" '{"http-basic": {"localhost:8080": {username: "x", password: $t}}}')"
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -w /work -e HOME=/work/home
    -e COMPOSER_HOME=/work/home/composer -e "COMPOSER_CACHE_DIR=/work/cache/${CACHE}"
    -e "COMPOSER_AUTH=${auth}" -e COMPOSER_NO_INTERACTION=1)
  mx_client composer "$COMPOSER_IMG" sh -c "$1"
}
clean_cache() { CACHE="clean-$1"; rm -rf "${WORK:?}/cache/${CACHE}"; } # NAME: a Composer cache with nothing in it

# mkpkg DIR NAME VERSION [TAG]: composer.json and a source file of a small package.
mkpkg() {
  mkdir -p "$WORK/$1/src"
  jq -n --arg n "$2" '{name: $n, description: "matrix package"}' >"$WORK/$1/composer.json"
  printf '%s@%s%s' "$2" "$3" "${4:-}" >"$WORK/$1/src/val.txt"
}
mkzip() { # DIR: archive the package with composer archive -> $WORK/zips/DIR.zip
  rm -f "$WORK/zips/$1.zip"
  composer_run "cd $1 && composer archive --format=zip --dir=/work/zips --file=$1"
}
build() { mkpkg "$@" && mkzip "$1"; } # DIR NAME VERSION [TAG]
upload() { # REGISTRY VERSION DIR -> HTTP status; the body lands in $WORK/last.json
  mx_api_form -o "$WORK/last.json" -w '%{http_code}' -F "version=$2" -F "zip=@${WORK}/zips/$3.zip" \
    "${T}/registries/$1/composer-packages"
}
upload_ok() { # REGISTRY VERSION DIR
  local got
  got="$(upload "$@")"
  [ "$got" = 201 ] || { echo "upload answered ${got}: $(cat "$WORK/last.json")"; return 1; }
}
upload_expect() { # EXPECTED REGISTRY VERSION DIR [REGEX]
  local want="$1" re="${5:-}" got
  got="$(upload "${@:2:3}")"
  [ "$got" = "$want" ] || { echo "upload answered ${got}, expected ${want}: $(cat "$WORK/last.json")"; return 1; }
  [ -z "$re" ] || grep -Eqi "$re" "$WORK/last.json" || { echo "body did not match /${re}/: $(cat "$WORK/last.json")"; return 1; }
}
publish() { build "$1" "$2" "$3" "${5:-}" && upload_ok "$4" "$3" "$1"; } # DIR NAME VERSION REGISTRY [TAG]

req() { jq -cn '[$ARGS.positional as $p | range(0; ($p | length); 2) | {($p[.]): $p[.+1]}] | add' --args "$@"; } # NAME CONSTRAINT...
project() { # DIR "URL URL" REQUIRE_JSON [STABILITY]
  rm -rf "${WORK:?}/$1"
  mkdir -p "$WORK/$1"
  jq -n --arg urls "$2" --argjson req "$3" --arg st "${4:-stable}" \
    '{repositories: ([($urls | split(" ")[]) | {type: "composer", url: .}] + [{"packagist.org": false}]), require: $req, "minimum-stability": $st}' \
    >"$WORK/$1/composer.json"
}
cinstall() { composer_run "cd $1 && composer install --no-interaction --no-progress --no-plugins --no-scripts 2>&1"; } # DIR
cupdate() { composer_run "cd $1 && composer update --no-interaction --no-progress --no-plugins --no-scripts 2>&1"; }  # DIR
runs() { # DIR NAME VERSION [TAG]: the installed package is the one asked for
  local got
  got="$(cat "$WORK/$1/vendor/$2/src/val.txt" 2>/dev/null)" || { echo "$2 is not installed in $1"; return 1; }
  [ "$got" = "$2@$3${4:-}" ] || { echo "got '${got}'"; return 1; }
}
lock_field() { jq -r --arg n "$2" ".packages[] | select(.name == \$n) | $3" "$WORK/$1/composer.lock"; } # DIR NAME JQPATH
lock_url_under() { # DIR NAME PREFIX: the lockfile's dist URL starts with PREFIX
  local got
  got="$(lock_field "$1" "$2" .dist.url)"
  case "$got" in "$3"*) ;; *) echo "dist url ${got} is not under $3"; return 1 ;; esac
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
sha1() { if command -v sha1sum >/dev/null; then sha1sum; else shasum -a 1; fi | awk '{print $1}'; }
authed() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$@"; }
p2() { authed "$1/p2/$2.json"; } # URL NAME
p2_versions() { p2 "$1" "$2" | jq -r --arg n "$2" '.packages[$n] | map(.version) | join(",")'; }
dist_sha() { authed "$(lock_field "$1" "$2" .dist.url)" | sha256; } # DIR NAME
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
http() { mx_status "$1" -H "Authorization: ${MX_BASIC}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
pkgs() { echo "${T}/registries/$1/composer-packages"; } # REGISTRY

# --------------------------------------------------------------- versions
mx_check "composer client (composer:2)" expect_output '^Composer version 2\.' composer_run "composer --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "composer") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "two hosted registries and two mirrors exist through the admin API" registries_listed
wrong_token() {
  AUTH_TOKEN=not-a-token project c-bad "$URL_A" "$(req "$PLAIN" '*')"
  AUTH_TOKEN=not-a-token cinstall c-bad
}
mx_check_fails "composer install with a wrong token is rejected" '401|authentication|unauthorized|could not be accessed' wrong_token

# --------------------------------------------- hosted registry A: publish
mx_check "upload a package (1.0.0)" publish p-plain1 "$PLAIN" 1.0.0 "$REG_A"
mx_check "upload a second version (1.1.0)" publish p-plain2 "$PLAIN" 1.1.0 "$REG_A"
root_has_prefix() {
  authed "${URL_A}/packages.json" | jq -e --arg u "${URL_A}/p2/%package%.json" --arg n "$PLAIN" \
    '."metadata-url" == $u and (."available-packages" | index($n) != null)' >/dev/null
}
mx_check "packages.json names the registry's own p2 URL under /composer/<slug>/ and lists the package" root_has_prefix
versions_listed() { [ "$(p2_versions "$URL_A" "$PLAIN")" = "1.1.0,1.0.0" ]; }
mx_check "the p2 document lists both versions, newest first" versions_listed

install_a() {
  project c-a "$URL_A" "$(req "$PLAIN" '1.0.0')"
  cinstall c-a && runs c-a "$PLAIN" 1.0.0 && lock_url_under c-a "$PLAIN" "${URL_A}/files/${PLAIN}/1.0.0/"
}
mx_check "composer install from the hosted registry; the lock's dist URL is under /composer/<slug>/" install_a
ORIG_SHA="$(dist_sha c-a "$PLAIN" 2>/dev/null || true)"
BUILT_SHA="$(sha256 <"$WORK/zips/p-plain1.zip")"
stored_is_built() { [ -n "$ORIG_SHA" ] && [ "$ORIG_SHA" = "$BUILT_SHA" ]; }
mx_check "the registry serves the exact bytes composer archive made" stored_is_built
shasum_matches() {
  [ "$(lock_field c-a "$PLAIN" .dist.shasum)" = "$(sha1 <"$WORK/zips/p-plain1.zip")" ]
}
mx_check "the lock's dist shasum is the sha1 of the stored zip" shasum_matches
newest_resolves() {
  project c-new "$URL_A" "$(req "$PLAIN" '^1.0')"
  cinstall c-new && runs c-new "$PLAIN" 1.1.0
}
mx_check "a caret constraint resolves the newest version" newest_resolves
pinned_clean() { clean_cache "$1"; rm -rf "${WORK:?}/$2/vendor"; cinstall "$2"; } # NAME DIR
mx_check "a pinned lock installs on a clean Composer cache and vendor directory" pinned_clean pin1 c-a
mx_check "a package the registry does not have is a 404, not a fetch from Packagist" http 404 "${URL_A}/p2/${UPN}.json"
missing_fails() {
  project c-missing "$URL_A" "$(req "mxv${RUNID}/nothing" '*')"
  cinstall c-missing
}
mx_check_fails "composer cannot find a package the registry does not have" 'could not be found|could not find' missing_fails

# ------------------------------------------------- dependency across hosted
mx_check "upload the dependency" publish p-dep "$DEP" 1.0.0 "$REG_A"
dep_pkg() { # a package that requires another hosted package
  mkpkg p-app "$APP" 1.0.0
  jq -n --arg n "$APP" --arg d "$DEP" '{name: $n, description: "matrix package", require: {($d): ">=1.0"}}' >"$WORK/p-app/composer.json"
  mkzip p-app && upload_ok "$REG_A" 1.0.0 p-app
}
mx_check "upload a package that depends on a hosted package" dep_pkg
dep_install() {
  project c-dep "$URL_A" "$(req "$APP" '1.0.0')"
  cinstall c-dep && runs c-dep "$DEP" 1.0.0 && lock_url_under c-dep "$DEP" "${URL_A}/files/"
}
mx_check "composer install resolves the dependency from the same registry" dep_install

# ----------------------------------------------------- duplicate upload
mx_check "a duplicate upload of the same version is refused (409)" upload_expect 409 "$REG_A" 1.0.0 p-plain1 'already|exists|published'
same_zip() { [ "$(dist_sha c-a "$PLAIN")" = "$ORIG_SHA" ] || { echo "zip changed after the duplicate"; return 1; }; }
mx_check "the original zip is byte-identical after the duplicate upload" same_zip
different_bytes() { build p-plain1x "$PLAIN" 1.0.0 " different" && upload_expect 409 "$REG_A" 1.0.0 p-plain1x 'already|exists|published'; }
mx_check "different bytes for an existing version are refused too" different_bytes
mx_check "the original zip is byte-identical after the different-bytes upload" same_zip
spelling() { upload_expect 409 "$REG_A" v1.0.0.0 p-plain1; }
mx_check "the same release in another spelling (v1.0.0.0) is the same version (409)" spelling

# ---------------------------------------------------- dev branch supersede
mx_check "upload a dev branch (dev-main)" publish p-dev1 "$DEVP" dev-main "$REG_A" " one"
DEV_REF1="$(jq -r '.reference // empty' "$WORK/last.json")"
dev_install() {
  project c-dev "$URL_A" "$(req "$DEVP" 'dev-main')" dev
  cinstall c-dev && runs c-dev "$DEVP" dev-main " one" && [ "$(lock_field c-dev "$DEVP" .dist.reference)" = "$DEV_REF1" ]
}
mx_check "composer installs the branch from the ~dev document and the lock records its reference" dev_install
mx_check "uploading the branch again is accepted and replaces the earlier upload" publish p-dev2 "$DEVP" dev-main "$REG_A" " two"
DEV_REF2="$(jq -r '.reference // empty' "$WORK/last.json")"
dev_moved() { [ -n "$DEV_REF1" ] && [ -n "$DEV_REF2" ] && [ "$DEV_REF1" != "$DEV_REF2" ]; }
mx_check "the replacement has a new dist reference" dev_moved
dev_old_lock() { # the lock from before the move still installs on a clean cache
  clean_cache dev1
  rm -rf "${WORK:?}/c-dev/vendor"
  cinstall c-dev && runs c-dev "$DEVP" dev-main " one"
}
mx_check "a lock pinned to the superseded upload still installs" dev_old_lock
dev_update() { cupdate c-dev && runs c-dev "$DEVP" dev-main " two" && [ "$(lock_field c-dev "$DEVP" .dist.reference)" = "$DEV_REF2" ]; }
mx_check "composer update follows the branch to the new upload" dev_update

# ------------------------------------------------------------ strict mode
strict_refuses() { build p-strict "$STRICT" 1.0.0 && upload_expect 403 "$REG_A" 1.0.0 p-strict 'strict mode'; }
mx_check "strict mode refuses a vendor no reservation covers (403, names strict mode)" strict_refuses
mx_check "the refused package is a 404" http 404 "${URL_A}/p2/${STRICT}.json"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "mxz${RUNID}")" = 201 ] || { echo "reservation not created"; return 1; }
  upload_ok "$REG_A" 1.0.0 p-strict && [ "$(p2_versions "$URL_A" "$STRICT")" = "1.0.0" ]
}
mx_check "after reserving the vendor, the strict-mode upload succeeds" add_strict_reservation

# ---------------------------------------------------- unsupported writes
mx_check "a write method on a hosted repository route is 405" http 405 -X POST "${URL_A}/packages.json"
mx_check "a mirror's repository route refuses a write (405)" http 405 -X POST "${URL_M}/packages.json"
mirror_upload_refused() { upload_expect 409 "$REG_M" 1.0.0 p-plain1; }
mx_check "the admin upload route refuses a mirror (409)" mirror_upload_refused

# ------------------------------------------------------------- abandoned
mx_check "upload the package used for the abandoned flag" publish p-aban "$ABAN" 1.0.0 "$REG_A"
aban_url() { echo "${T}/registries/${REG_A}/composer-packages/${ABAN}/abandoned"; }
set_abandoned() { [ "$(admin PUT "$(aban_url)" '{"replacement":"mxv/other"}')" = 200 ]; }
mx_check "the admin API sets the abandoned flag with a replacement" set_abandoned
aban_in_p2() { p2 "$URL_A" "$ABAN" | jq -e --arg n "$ABAN" '.packages[$n][0].abandoned == "mxv/other"' >/dev/null; }
mx_check "the p2 document carries the abandoned replacement" aban_in_p2
aban_warns() {
  project c-aban "$URL_A" "$(req "$ABAN" '1.0.0')"
  expect_output 'abandoned.*mxv/other' cinstall c-aban && runs c-aban "$ABAN" 1.0.0
}
mx_check "composer install warns the package is abandoned (naming the replacement) and still installs it" aban_warns
clear_abandoned() { [ "$(admin DELETE "$(aban_url)")" = 200 ] && ! p2 "$URL_A" "$ABAN" | jq -e '.packages[][0].abandoned' >/dev/null; }
mx_check "clearing the flag removes it from the document" clear_abandoned
aban_quiet() {
  project c-aban2 "$URL_A" "$(req "$ABAN" '1.0.0')"
  local out
  out="$(cinstall c-aban2)" && ! printf '%s' "$out" | grep -qi abandoned
}
mx_check "composer install no longer warns" aban_quiet

# ----------------------------------------------------- remove / restore
mx_check "upload the package used for removal (1.0.0)" publish p-rm1 "$RMP" 1.0.0 "$REG_A"
mx_check "upload the package used for removal (1.1.0)" publish p-rm2 "$RMP" 1.1.0 "$REG_A"
rm_project() { project c-rm "$URL_A" "$(req "$RMP" '1.0.0')"; cinstall c-rm; }
mx_check "composer install a project pinned to the version that will be removed" rm_project
rm_pinned() { clean_cache "$1"; rm -rf "${WORK:?}/c-rm/vendor"; cinstall c-rm; } # NAME
remove_rm() {
  local got
  got="$(admin POST "$(pkgs "$REG_A")/remove" "{\"package\":\"${RMP}\",\"version\":\"1.0.0\"}")"
  [ "$got" = 200 ] || { echo "removal answered '${got}'"; return 1; }
}
mx_check "admin removal of the version answers 200" remove_rm
removed_gone() { [ "$(p2_versions "$URL_A" "$RMP")" = "1.1.0" ]; }
mx_check "the removed version leaves the p2 document" removed_gone
removed_zip_404() { http 404 "$(lock_field c-rm "$RMP" .dist.url)"; }
mx_check "the removed version's zip is a 404 at once" removed_zip_404
mx_check_fails "a pinned lock install of the removed version fails on a clean cache" '404|could not|failed to download' rm_pinned rm1
reupload_removed() { upload_expect 409 "$REG_A" 1.0.0 p-rm1; }
mx_check "the removed version can never be uploaded again (409)" reupload_removed
restore_rm() {
  local got
  got="$(admin POST "$(pkgs "$REG_A")/restore" "{\"package\":\"${RMP}\",\"version\":\"1.0.0\"}")"
  [ "$got" = 200 ] || { echo "restore answered '${got}'"; return 1; }
}
mx_check "the admin restore route restores the version" restore_rm
rm_pinned_ok() { rm_pinned rm2 >/dev/null && runs c-rm "$RMP" 1.0.0; }
mx_check "after the restore the pinned lock installs on a clean cache" rm_pinned_ok
restored_listed() { [ "$(p2_versions "$URL_A" "$RMP")" = "1.1.0,1.0.0" ]; }
mx_check "the restored version is listed again" restored_listed

# -------------------------------- every version removed: no fall-through
mx_check "upload the package whose every version will be removed (registry A)" publish p-gone-a "$GONE" 1.0.0 "$REG_A"
mx_check "upload a package of the same name to registry B (2.0.0)" publish p-gone-b "$GONE" 2.0.0 "$REG_B"
remove_all() { [ "$(admin POST "$(pkgs "$REG_A")/remove" "{\"package\":\"${GONE}\"}")" = 200 ]; }
mx_check "admin removal of every version answers 200" remove_all
empty_list() { [ "$(authed "${URL_A}/p2/${GONE}.json" | jq -c --arg n "$GONE" '.packages[$n]')" = "[]" ]; }
mx_check "the all-removed package's p2 document is 200 with an empty version list" empty_list
still_listed() { authed "${URL_A}/packages.json" | jq -e --arg n "$GONE" '."available-packages" | index($n) != null' >/dev/null; }
mx_check "the all-removed package stays in available-packages" still_listed
no_fall_through() {
  project c-gone "$URL_A $URL_B" "$(req "$GONE" '*')"
  cinstall c-gone
}
mx_check_fails "composer does not fall through to the same name in the next repository" 'could not be found|could not find|matching' no_fall_through
b_only() {
  project c-gone-b "$URL_B" "$(req "$GONE" '*')"
  cinstall c-gone-b && runs c-gone-b "$GONE" 2.0.0
}
mx_check "registry B on its own serves its package" b_only

# ------------------------------------------------- independent hosted names
mx_check "upload the same package name to hosted registry B (2.0.0)" publish p-plainb "$PLAIN" 2.0.0 "$REG_B"
independent() {
  [ "$(p2_versions "$URL_B" "$PLAIN")" = "2.0.0" ] && [ "$(p2_versions "$URL_A" "$PLAIN")" = "1.1.0,1.0.0" ]
}
mx_check "the same name in two hosted registries is two independent packages" independent
b_install() {
  project c-b "$URL_B" "$(req "$PLAIN" '*')"
  cinstall c-b && runs c-b "$PLAIN" 2.0.0 && lock_url_under c-b "$PLAIN" "${URL_B}/files/${PLAIN}/2.0.0/"
}
mx_check "a project built from registry B gets B's version and B's address in the lock" b_install

# ------------------------------------------------------------------- mirror
mirror_install_n() {
  project c-mn "$URL_M" "$(req "$UPN" '*')"
  cinstall c-mn && [ "$(cat "$WORK/c-mn/vendor/${UPN}/src/val.txt")" = "upstream ${UPN}" ]
}
mx_check "composer install through the mirror without a credential" mirror_install_n
mirror_lock() { lock_url_under c-mn "$UPN" "${URL_M}/dists/${UPN}/"; }
mx_check "the mirror's lock dist URL is under /composer/<mirror>/dists/" mirror_lock
mirror_install_c() {
  project c-mc "$URL_C" "$(req "$UPC" '*' "$UPF" '*')"
  cinstall c-mc && lock_url_under c-mc "$UPC" "${URL_C}/dists/${UPC}/" && lock_url_under c-mc "$UPF" "${URL_C}/dists/${UPF}/"
}
mx_check "composer install through the mirror with an upstream credential (own-host and far-host archives)" mirror_install_c
no_auth_seen() { ! fake_requests | grep -E "(/p2/|/zip/)${UPN}" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the upstream no Authorization header" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests)"
  printf '%s\n' "$reqs" | grep -q "^GET /p2/${UPC}.json auth=yes" || { echo "the p2 request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /zip/${UPC}.zip auth=yes" || { echo "the own-host archive request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to its upstream's index and own archives" credential_seen
second_host_clean() {
  far_requests | grep -q "^GET /zip/${UPF}.zip " || { echo "the far host was never asked for the archive"; far_requests; return 1; }
  ! far_requests | grep -q 'auth=yes' || { echo "the second host received Authorization:"; far_requests; return 1; }
}
mx_check "the archive on a second host was fetched without Authorization" second_host_clean
only_the_credential() { # the client's kurra token never reaches the upstream
  local seen
  seen="$(curl -sf "http://localhost:${FAKE_PORT}/__auths" | jq -r '.[]')"
  [ "$seen" = "$UPSTREAM_CRED_AUTH" ] || { echo "upstream saw: ${seen}"; return 1; }
}
mx_check "the only Authorization value the upstream saw is the mirror's credential, never the client's token" only_the_credential

# ------------------------------------------------------- ever-hosted deny
cache_shadow() {
  project c-sh-pre "$URL_M" "$(req "$SHADOW" '*')"
  cinstall c-sh-pre && [ -f "$WORK/c-sh-pre/vendor/${SHADOW}/src/val.txt" ]
}
mx_check "the mirror serves, and caches, a public name before a hosted registry uploads it" cache_shadow
guardrail_refuses() { build p-shadow "$SHADOW" 5.0.0 && upload_expect 409 "$REG_B" 5.0.0 p-shadow 'already public|override'; }
mx_check "uploading that public name to hosted registry B is refused until an override is recorded (409)" guardrail_refuses
OVERRIDE_BODY="{\"ecosystem\":\"composer\",\"name\":\"${SHADOW}\"}"
record_override() { [ "$(admin PUT "${T}/shadow-overrides" "$OVERRIDE_BODY")" = 200 ]; }
mx_check "a registries:admin override for the name is recorded" record_override
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=composer&name=${SHADOW}'"
mx_check "the upload to hosted registry B now succeeds" upload_ok "$REG_B" 5.0.0 p-shadow
SHADOW_REF="$(printf 'ref:%s' "$SHADOW" | sha1)"
shadow_denied() {
  local slug base
  for slug in "$SM" "$SC" packagist; do
    base="${MX_BASE}/composer/${slug}"
    http 403 "${base}/p2/${SHADOW}.json" || return 1
    http 403 "${base}/p2/${SHADOW}~dev.json" || return 1
    http 403 "${base}/dists/${SHADOW}/${SHADOW_REF}.zip" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry uploaded: p2, ~dev and the cached dist" shadow_denied
shadow_composer() {
  clean_cache shadow
  project c-sh-post "$URL_M" "$(req "$SHADOW" '*')"
  cinstall c-sh-post
}
mx_check_fails "composer install through the mirror stops for that name (HTTP 403)" '403' shadow_composer
shadow_hosted() {
  project c-sh-b "$URL_B" "$(req "$SHADOW" '5.0.0')"
  cinstall c-sh-b && runs c-sh-b "$SHADOW" 5.0.0
}
mx_check "the hosted registry itself still serves the name" shadow_hosted
shadow_advisory() { # the advisory route drops the name instead of forwarding it
  local body
  body="$(mx_curl -f -X POST -H "Authorization: ${MX_BASIC}" -H 'Content-Type: application/x-www-form-urlencoded' \
    --data-urlencode "packages[]=${SHADOW}" "${URL_M}/api/security-advisories/")" || return 1
  printf '%s' "$body" | jq -e --arg n "$SHADOW" '.advisories | has($n) | not' >/dev/null
}
mx_check "the mirror's advisory route does not forward the hosted name" shadow_advisory

# -------------------------------------------------------------- oversize
big_upload() {
  mkpkg p-big "$BIG" 1.0.0
  cp "$WORK/big.bin" "$WORK/p-big/src/blob.bin"
  mkzip p-big && upload_expect 413 "$REG_A" 1.0.0 p-big
}
mx_check "an upload of a ~2 MiB zip is rejected with 413 (the stack sets 1 MiB)" big_upload
mx_check "the rejected oversize package was not stored (404)" http 404 "${URL_A}/p2/${BIG}.json"

# ================================================================ delivery mode
# Hosted registry A (PLAIN 1.0.0, ORIG_SHA; c-a is its locked project) and the
# mirror (UPN; c-mn is its locked project, cached above).
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="$(lock_field c-a "$PLAIN" .dist.url)"
DLV_MIRROR_URL="$(lock_field c-mn "$UPN" .dist.url)"
DLV_UPSTREAM_SHA="$(curl -sf "http://localhost:${FAKE_PORT}/zip/${UPN}.zip" | sha256)"
dl_known() { [ -n "$ORIG_SHA" ] && [ -n "$DLV_HOSTED_URL" ] && [ -n "$DLV_MIRROR_URL" ] && [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the dist URLs and reference hashes are known" dl_known

# dl_composer DIR NAME EXPECTED: composer installs the locked project on an
# empty cache and vendor directory.
dl_composer() {
  pinned_clean "dl$RANDOM$RANDOM" "$1" || return 1
  [ "$(cat "$WORK/$1/vendor/$2/src/val.txt")" = "$3" ] || { echo "installed package differs"; return 1; }
}
mx_check "delivery proxy: composer installs a hosted dist, storage untouched" mx_dlv_proxy "$REG_A" dl_composer c-a "$PLAIN" "${PLAIN}@1.0.0"
mx_check "delivery proxy: composer installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_composer c-mn "$UPN" "upstream ${UPN}"
mx_check "delivery redirect: the hosted dist answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's dist answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "${URL_A}/packages.json" && http 200 "${URL_A}/p2/${PLAIN}.json" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: packages.json and p2 stream (200) and an unauthenticated dist GET is 401" dl_streams
mx_check "delivery redirect: the hosted dist's bytes through the redirect are what composer archive made" mx_dlv_bytes "$ORIG_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's dist bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
mx_check "delivery redirect: composer installs a hosted dist from storage (shasum verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_composer c-a "$PLAIN" "${PLAIN}@1.0.0"
mx_check "delivery redirect: composer installs through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_composer c-mn "$UPN" "upstream ${UPN}"

# ================================================================ blocked versions
# A manual block keeps the version out of the p2 documents and refuses its
# dist download with 451. Hosted: PLAIN 1.1.0 of registry A (1.0.0 stays).
# Mirror: UPN 1.0.0, the only version its upstream serves.
mx_delivery "$REG_A" proxy || fail_setup "could not put ${SA} back to proxy delivery"
mx_delivery "$REG_M" proxy || fail_setup "could not put ${SM} back to proxy delivery"
is() { [ "$1" = "$2" ] || { echo "got '$1', expected '$2'"; return 1; }; } # GOT WANT
# The blocks are set in this shell, so their cleanup is registered here too.
mx_on_exit "mx_unblock composer true '${PLAIN}' 1.1.0"
mx_on_exit "mx_unblock composer false '${UPN}' 1.0.0"
# resolved DIR REGISTRY-URL NAME CONSTRAINT: a clean install; prints the locked version.
resolved() {
  clean_cache "blk$RANDOM$RANDOM"
  project "$1" "$2" "$(req "$3" "$4")"
  cupdate "$1" >&2 || return 1
  lock_field "$1" "$3" .version
}
BLK_DIST_A="$(lock_field c-new "$PLAIN" .dist.url)" # the dist URL of PLAIN 1.1.0
BLK_DIST_M="$(lock_field c-mn "$UPN" .dist.url)"
blk_p2_lacks() { # URL NAME VERSION
  p2 "$1" "$2" | jq -e --arg n "$2" --arg v "$3" '[.packages[$n][]? | .version] | index($v) == null' >/dev/null \
    || { echo "p2 still lists $3:"; p2 "$1" "$2" | jq -c --arg n "$2" '[.packages[$n][]? | .version]'; return 1; }
}
blk_reason() { mx_curl -H "Authorization: ${MX_BASIC}" "$1" | grep -qF "$MX_BLOCK_REASON"; } # URL
mx_check "blocked hosted: before the block ^1.0 resolves 1.1.0" is "$(resolved c-blk-pre "$URL_A" "$PLAIN" '^1.0')" 1.1.0
mx_check "blocked hosted: the dist URL of 1.1.0 is known" bash -c "[ -n '${BLK_DIST_A}' ]"
mx_check "blocked hosted: the block on 1.1.0 is set (201)" is "$(mx_block composer true "$PLAIN" 1.1.0)" 201
mx_check "blocked hosted: the p2 document leaves 1.1.0 out" blk_p2_lacks "$URL_A" "$PLAIN" 1.1.0
mx_check "blocked hosted: the p2 document still lists 1.0.0" is "$(p2_versions "$URL_A" "$PLAIN")" 1.0.0
mx_check "blocked hosted: composer update with ^1.0 resolves 1.0.0" is "$(resolved c-blk "$URL_A" "$PLAIN" '^1.0')" 1.0.0
mx_check "blocked hosted: composer update with * resolves 1.0.0" is "$(resolved c-blk2 "$URL_A" "$PLAIN" '*')" 1.0.0
blk_pin() { clean_cache "blk$RANDOM"; project c-blk-pin "$URL_A" "$(req "$PLAIN" '1.1.0')"; cupdate c-blk-pin; }
mx_check_fails "blocked hosted: an exact pin on 1.1.0 finds nothing" 'does not match the constraint|could not be found|could not find|no matching' blk_pin
mx_check "blocked hosted: the 1.1.0 dist answers 451" http 451 "$BLK_DIST_A"
mx_check "blocked hosted: the 451 body carries the reason" blk_reason "$BLK_DIST_A"
mx_check "blocked hosted: unblocking answers 204" is "$(mx_unblock composer true "$PLAIN" 1.1.0)" 204
mx_check "blocked hosted: after the unblock ^1.0 resolves 1.1.0 again" is "$(resolved c-blk-unb "$URL_A" "$PLAIN" '^1.0')" 1.1.0

mx_check "blocked mirror: the block on the upstream's 1.0.0 is set (201)" is "$(mx_block composer false "$UPN" 1.0.0)" 201
mx_check "blocked mirror: the p2 document leaves 1.0.0 out" blk_p2_lacks "$URL_M" "$UPN" 1.0.0
blk_mirror_any() { clean_cache "blk$RANDOM"; project c-blk-m "$URL_M" "$(req "$UPN" '*')"; cupdate c-blk-m; }
mx_check_fails "blocked mirror: composer update with * finds nothing" 'could not be found|could not find|matching|no matching' blk_mirror_any
blk_mirror_pin() { clean_cache "blk$RANDOM"; project c-blk-mp "$URL_M" "$(req "$UPN" '1.0.0')"; cupdate c-blk-mp; }
mx_check_fails "blocked mirror: an exact pin on 1.0.0 finds nothing" 'could not be found|could not find|matching|no matching' blk_mirror_pin
mx_check "blocked mirror: the 1.0.0 dist answers 451" http 451 "$BLK_DIST_M"
mx_check "blocked mirror: the 451 body carries the reason" blk_reason "$BLK_DIST_M"
mx_check "blocked mirror: unblocking answers 204" is "$(mx_unblock composer false "$UPN" 1.0.0)" 204
mx_check "blocked mirror: after the unblock * resolves 1.0.0 again" is "$(resolved c-blk-munb "$URL_M" "$UPN" '*')" 1.0.0

mx_finish
