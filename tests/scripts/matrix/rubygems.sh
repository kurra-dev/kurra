#!/usr/bin/env bash
# RubyGems against hosted and mirror registries, with the real gem and Bundler
# (compact index) clients from the ruby:3.3-slim image in containers. Each run
# creates two hosted registries and two mirrors (one with an upstream
# credential) of a throwaway fake gem source: nothing reaches rubygems.org. The
# seeded rubygems mirror is pointed at the fake for the run and restored at
# exit. Every command gets its own HOME, GEM_HOME and Bundler cache under a
# temp dir, never the host's.
#   publish/install: gem push, bundle install and bundle lock from a hosted
#     registry; lockfile remotes and the compact index carry
#     /rubygems/<slug>/; a pinned lockfile installs on a clean cache; the
#     index checksum equals the sha256 of the stored .gem; gem install from a
#     hosted registry is refused (Bundler only)
#   writes: a duplicate push is refused and keeps the original gem (real gem
#     and the raw wire); strict mode refuses an unreserved name until it is
#     reserved; owner changes are refused with a message
#   removal: gem yank is a removal (the pinned install fails, the version can
#     never be pushed again) and an admin removal likewise, until the restore
#     route brings it back
#   isolation: the same name in two hosted registries is two gems
#   mirrors: bundle install through a mirror with and without a credential
#     (sent to the upstream only when configured); a name a hosted registry
#     published is 403 on every mirror, cached copies included; a mirror
#     refuses a push
#   limits: an oversize push is 413
#   delivery mode: Bundler installs a hosted gem and a mirrored one without
#     touching storage in proxy mode; in redirect mode the .gem answers 307
#     to a presigned URL (the compact index streams), Bundler follows it
#     with no Authorization and the gem matches the index checksum; the gem
#     command cannot use these registries at all (no Marshal indexes)
# A removed version can never be pushed again, so each run leaves uniquely
# named gems on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

RUBY_IMG="ruby:3.3-slim"
PY_IMG="python:3-alpine"
mx_pull "$RUBY_IMG"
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
SA="mx-gem-a-${RUNID}"
SB="mx-gem-b-${RUNID}"
SM="mx-gem-m-${RUNID}"
SC="mx-gem-c-${RUNID}"
PLAIN="mxr${RUNID}-plain"
DEP="mxr${RUNID}-dep"
YK="mxr${RUNID}-yank"
RM="mxr${RUNID}-rm"
RAW="mxr${RUNID}-raw"
BIG="mxr${RUNID}-big"
STRICT="mxz${RUNID}-strict"
UPN="mxupn${RUNID}"
UPC="mxupc${RUNID}"
SHADOW="mxshadow${RUNID}"
URL_A="${MX_BASE}/rubygems/${SA}"
URL_B="${MX_BASE}/rubygems/${SB}"
URL_M="${MX_BASE}/rubygems/${SM}"
URL_C="${MX_BASE}/rubygems/${SC}"
SRC_A="https://x:${MX_TOKEN}@localhost:8080/rubygems/${SA}"
SRC_B="https://x:${MX_TOKEN}@localhost:8080/rubygems/${SB}"
SRC_M="https://x:${MX_TOKEN}@localhost:8080/rubygems/${SM}"
SRC_C="https://x:${MX_TOKEN}@localhost:8080/rubygems/${SC}"

# Fake upstream, reached by kurra through the host gateway (allowlisted by
# stack.sh).
FAKE_CT="kurra-matrix-fakegems-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 \
  -v "${PWD}/tests/scripts/matrix/files/fake-rubygems-source.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 "$UPN" "$UPC" "$SHADOW" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake gem source did not start"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

# The seeded rubygems mirror points at the public source, which the public-name
# guardrail would probe on every first push: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="rubygems" and .slug=="rubygems") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded rubygems mirror"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "{\"upstream_url\":\"${UPSTREAM_URL}\"}" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded rubygems mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://rubygems.org\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-gem-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"rubygems\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"rubygems\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"rubygems\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"rubygems\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "mxr${RUNID}-*")" = 201 ] || fail_setup "reserve mxr${RUNID}-*"
# Registry B pushes names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
# SHADOW is served by the mirrors' upstream, so pushing it needs the override.
OVERRIDE_BODY="{\"ecosystem\":\"rubygems\",\"name\":\"${SHADOW}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=rubygems&name=${SHADOW}'"

mkdir -p "$WORK/home"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

# ----------------------------------------------------------------- helpers
BHOME=main
API_KEY="$MX_TOKEN"
# ruby_run CMD: run `sh -c CMD` in a ruby container with its own HOME,
# GEM_HOME and Bundler cache; /work is the shared temp dir. Bundler installs
# into ./vendor of the project directory.
ruby_run() {
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -w /work -e HOME=/work/home
    -e GEM_HOME=/work/gem-home -e "BUNDLE_USER_HOME=/work/bundle-user/${BHOME}"
    -e BUNDLE_APP_CONFIG=/work/home/.bundle-app -e BUNDLE_PATH=vendor
    -e "GEM_HOST_API_KEY=${API_KEY}" -e LANG=C.UTF-8)
  mx_client ruby "$RUBY_IMG" sh -c "$1"
}
clean_home() { BHOME="clean-$1"; rm -rf "${WORK:?}/bundle-user/${BHOME}"; } # NAME: a Bundler cache with no index

# mkgem DIR NAME VERSION [SUMMARY]: gemspec and library of a small gem.
mkgem() {
  mkdir -p "$WORK/$1/lib"
  local lib="${2//-/_}"
  printf 'MXVAL = "%s@%s"\n' "$2" "$3" >"$WORK/$1/lib/${lib}.rb"
  printf 'Gem::Specification.new do |s|\n  s.name = "%s"\n  s.version = "%s"\n  s.summary = "%s"\n  s.authors = ["matrix"]\n  s.files = ["lib/%s.rb"]\nend\n' \
    "$2" "$3" "${4:-matrix}" "$lib" >"$WORK/$1/$2.gemspec"
}
build() { mkgem "$@"; ruby_run "cd $1 && gem build $2.gemspec"; } # DIR NAME VERSION [SUMMARY]
push() { ruby_run "cd $1 && gem push $2-$3.gem --host $4"; }      # DIR NAME VERSION URL
publish() { build "$1" "$2" "$3" "${5:-}" && push "$1" "$2" "$3" "$4"; } # DIR NAME VERSION URL [SUMMARY]
# project DIR SOURCE GEMLINES: a Gemfile for the source with the given gem lines.
project() {
  rm -rf "${WORK:?}/$1"
  mkdir -p "$WORK/$1"
  printf "source '%s'\n%b" "$2" "$3" >"$WORK/$1/Gemfile"
}
gem_line() { printf "gem '%s', '%s'\n" "$1" "$2"; } # NAME VERSION
install() { ruby_run "cd $1 && bundle install"; }  # DIR
runs() { # DIR NAME VERSION: the installed gem loads and is the version asked for
  local out lib="${2//-/_}"
  out="$(ruby_run "cd $1 && bundle exec ruby -e 'require \"${lib}\"; puts MXVAL'")" || return 1
  [ "$out" = "$2@$3" ] || { echo "got '$out'"; return 1; }
}
lock_remote() { # DIR URL: the lockfile records the registry under /rubygems/<slug>/
  grep -q "remote: $2/\$" "$WORK/$1/Gemfile.lock" || {
    echo "Gemfile.lock has no remote $2/:"
    grep remote "$WORK/$1/Gemfile.lock" || true
    return 1
  }
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
download() { mx_curl -f -H "Authorization: ${MX_TOKEN}" "$1/gems/$2-$3.gem"; } # URL NAME VERSION
download_sha() { download "$@" | sha256; }
info() { mx_curl -f -H "Authorization: ${MX_TOKEN}" "$1/info/$2"; }           # URL NAME
versions() { mx_curl -f -H "Authorization: ${MX_TOKEN}" "$1/versions"; }
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
http() { mx_status "$1" -H "Authorization: ${MX_TOKEN}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status

# --------------------------------------------------------------- versions
mx_check "gem client (ruby:3.3-slim)" expect_output '^3\.' ruby_run "gem --version"
mx_check "bundler client (ruby:3.3-slim)" expect_output '^Bundler version 2\.' ruby_run "bundle --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "rubygems") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "two hosted registries and two mirrors exist through the admin API" registries_listed
wrong_key() { API_KEY=not-a-token publish p-bad "$PLAIN" 9.9.9 "$URL_A"; }
mx_check_fails "gem push with a wrong key is rejected" '401|unauthorized|access denied|authenticat|invalid or revoked' wrong_key
wrong_token() {
  project c-bad "https://x:not-a-token@localhost:8080/rubygems/${SA}" "$(gem_line "$PLAIN" '>= 0')"
  install c-bad
}
mx_check_fails "bundle install with a wrong token is rejected" '401|authentication|bad username|unauthorized|could not' wrong_token

# --------------------------------------------- hosted registry A: publish
mx_check "gem push a gem (1.0.0)" publish p-plain1 "$PLAIN" 1.0.0 "$URL_A"
mx_check "gem push a second version (1.1.0)" publish p-plain2 "$PLAIN" 1.1.0 "$URL_A"
ORIG_SHA="$(download_sha "$URL_A" "$PLAIN" 1.0.0 2>/dev/null || true)"
BUILT_SHA="$(sha256 <"$WORK/p-plain1/${PLAIN}-1.0.0.gem")"
stored_is_built() { [ -n "$ORIG_SHA" ] && [ "$ORIG_SHA" = "$BUILT_SHA" ]; }
mx_check "the registry serves the exact bytes gem built" stored_is_built
index_checksum() {
  info "$URL_A" "$PLAIN" | grep -Eq "^1\.0\.0 .*checksum:${ORIG_SHA}(,|\$)" || { info "$URL_A" "$PLAIN"; return 1; }
}
mx_check "the compact index checksum equals the sha256 of the stored gem" index_checksum
versions_list() { versions "$URL_A" | grep -q "^${PLAIN} 1.0.0,1.1.0 "; }
mx_check "versions lists both versions of the gem" versions_list

install_a() {
  project c-a "$SRC_A" "$(gem_line "$PLAIN" '= 1.0.0')"
  install c-a && runs c-a "$PLAIN" 1.0.0 && lock_remote c-a "$URL_A"
}
mx_check "bundle install from the hosted registry; the lockfile remote is under /rubygems/<slug>/" install_a
bundle_lock() {
  project c-lock "$SRC_A" "$(gem_line "$PLAIN" '>= 1.0')"
  ruby_run "cd c-lock && bundle lock" && lock_remote c-lock "$URL_A" && grep -q "${PLAIN} (1.1.0)" "$WORK/c-lock/Gemfile.lock"
}
mx_check "bundle lock resolves the newest version and records the registry address" bundle_lock
pinned_clean() { clean_home "$1"; rm -rf "${WORK:?}/$2/vendor"; install "$2"; } # NAME DIR
mx_check "a pinned lockfile installs on a clean Bundler cache and gem directory" pinned_clean pin1 c-a
gem_install_refused() {
  ruby_run "gem install ${PLAIN} --clear-sources --source ${SRC_A} --no-document"
}
mx_check_fails "gem install from a hosted registry fails (it needs Marshal indexes; use Bundler)" '404|not found|could not find' gem_install_refused
legacy_explains() {
  local body
  body="$(mx_curl -H "Authorization: ${MX_TOKEN}" "${URL_A}/specs.4.8.gz")"
  printf '%s' "$body" | grep -qi 'bundler' || { echo "legacy index body: $body"; return 1; }
  http 404 "${URL_A}/specs.4.8.gz"
}
mx_check "the legacy index is a 404 whose body points to Bundler" legacy_explains
mx_check "a gem the registry does not have is a 404, not a fetch from rubygems.org" http 404 "${URL_A}/info/rake"

# ------------------------------------------------- dependency across hosted
mx_check "gem push the dependency" publish p-dep "$DEP" 1.0.0 "$URL_A"
dep_gem() { # a gem that depends on another hosted gem
  mkgem p-dependent mxr${RUNID}-app 1.0.0
  printf 'Gem::Specification.new do |s|\n  s.name = "mxr%s-app"\n  s.version = "1.0.0"\n  s.summary = "matrix"\n  s.authors = ["matrix"]\n  s.files = ["lib/mxr%s_app.rb"]\n  s.add_dependency "%s", ">= 1.0"\nend\n' \
    "$RUNID" "$RUNID" "$DEP" >"$WORK/p-dependent/mxr${RUNID}-app.gemspec"
  ruby_run "cd p-dependent && gem build mxr${RUNID}-app.gemspec" && push p-dependent "mxr${RUNID}-app" 1.0.0 "$URL_A"
}
mx_check "gem push a gem that depends on a hosted gem" dep_gem
dep_install() {
  project c-dep "$SRC_A" "$(gem_line "mxr${RUNID}-app" '= 1.0.0')"
  install c-dep && runs c-dep "$DEP" 1.0.0 && grep -q "${DEP} (1.0.0)" "$WORK/c-dep/Gemfile.lock"
}
mx_check "bundle install resolves the dependency from the same registry" dep_install

# --------------------------------------------------------- duplicate push
mx_check_fails "gem push of the same version again is refused with gem's message" 'Repushing of gem versions is not allowed' \
  push p-plain1 "$PLAIN" 1.0.0 "$URL_A"
same_gem() { [ "$(download_sha "$URL_A" "$PLAIN" 1.0.0)" = "$ORIG_SHA" ] || { echo "gem changed after the duplicate"; return 1; }; }
mx_check "the original gem is byte-identical after the duplicate push" same_gem
different_bytes() {
  build p-plain1x "$PLAIN" 1.0.0 "different summary" && push p-plain1x "$PLAIN" 1.0.0 "$URL_A"
}
mx_check_fails "different bytes for an existing version are refused too" 'Repushing of gem versions is not allowed' different_bytes
mx_check "the original gem is byte-identical after the different-bytes push" same_gem
raw_push() { # EXPECTED GEMFILE: POST the .gem to registry A from the namespace
  local got
  docker cp "$WORK/$2" "${MX_CURL_CT}:/tmp/raw.gem"
  got="$(mx_curl -o /dev/null -w '%{http_code}' -X POST -H "Authorization: ${MX_TOKEN}" --data-binary "@/tmp/raw.gem" "${URL_A}/api/v1/gems")"
  [ "$got" = "$1" ] || { echo "raw push answered ${got}, expected $1"; return 1; }
}
mx_check "raw wire: build the gem used for raw pushes" build p-raw "$RAW" 1.0.0
RAW_SHA="$(sha256 <"$WORK/p-raw/${RAW}-1.0.0.gem" 2>/dev/null || true)"
mx_check "raw wire: a push is accepted (200)" raw_push 200 "p-raw/${RAW}-1.0.0.gem"
mx_check "raw wire: the same bytes again are rejected (409)" raw_push 409 "p-raw/${RAW}-1.0.0.gem"
raw_same() { [ "$(download_sha "$URL_A" "$RAW" 1.0.0)" = "$RAW_SHA" ] || { echo "raw gem changed or disappeared"; return 1; }; }
mx_check "raw wire: the original gem is byte-identical after the duplicate" raw_same

# ------------------------------------------------------------- strict mode
mx_check_fails "strict mode refuses a name no reservation covers (the message gem prints)" 'strict mode|reserv' \
  publish p-strict "$STRICT" 1.0.0 "$URL_A"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  push p-strict "$STRICT" 1.0.0 "$URL_A" && info "$URL_A" "$STRICT" | grep -q '^1.0.0 '
}
mx_check "after reserving the name, the strict-mode push succeeds" add_strict_reservation

# ---------------------------------------------------------- owner commands
owner_add() { ruby_run "gem owner ${PLAIN} --add someone@example.com --host ${URL_A}"; }
mx_check_fails "gem owner --add prints the unsupported message" 'not supported|501|roles|tokens' owner_add
mx_check "the owner command changed nothing: both versions are still listed" versions_list

# ------------------------------------------------------- gem yank (removal)
mx_check "gem push the gem used for yank (1.0.0)" publish p-yk1 "$YK" 1.0.0 "$URL_A"
mx_check "gem push the gem used for yank (1.1.0)" publish p-yk2 "$YK" 1.1.0 "$URL_A"
project c-yank-pin "$SRC_A" "$(gem_line "$YK" '= 1.0.0')"
mx_check "bundle install a project pinned to the version that will be yanked" install c-yank-pin
mx_check "gem yank the version" expect_output 'Successfully yanked' ruby_run "gem yank ${YK} -v 1.0.0 --host ${URL_A}"
yank_in_index() {
  versions "$URL_A" | grep -q "^${YK} -1.0.0,1.1.0 " && ! info "$URL_A" "$YK" | grep -q '^1.0.0 ' && info "$URL_A" "$YK" | grep -q '^1.1.0 '
}
mx_check "versions marks the yanked version with - and info drops it" yank_in_index
mx_check "the yanked gem file is a 404 at once" http 404 "${URL_A}/gems/${YK}-1.0.0.gem"
yank_pinned() { clean_home yank; rm -rf "${WORK:?}/c-yank-pin/vendor"; install c-yank-pin; }
mx_check_fails "a pinned lockfile install of the yanked version fails on a clean cache" 'no longer be found|has removed it|could not find|404' yank_pinned
mx_check "yanking the version again prints the already-yanked message" expect_output 'already been yanked' ruby_run "gem yank ${YK} -v 1.0.0 --host ${URL_A}"
mx_check_fails "the yanked version can never be pushed again" 'Repushing of gem versions is not allowed|removed|yanked' \
  push p-yk1 "$YK" 1.0.0 "$URL_A"
mx_check_fails "gem has no unyank for a hosted registry (--undo is refused)" 'undo|unknown|invalid|not' ruby_run "gem yank ${YK} -v 1.0.0 --undo --host ${URL_A}"
yank_restore() {
  [ "$(admin POST "${T}/registries/${REG_A}/rubygems-gems/${YK}/1.0.0/restore" '{"reason":"matrix"}')" = 200 ] || return 1
  clean_home yank2
  rm -rf "${WORK:?}/c-yank-pin/vendor"
  install c-yank-pin && runs c-yank-pin "$YK" 1.0.0
}
mx_check "the admin restore route brings a yanked version back and the pin installs" yank_restore

# ----------------------------------------------------------- remove / restore
mx_check "gem push the gem used for removal (1.0.0)" publish p-rm1 "$RM" 1.0.0 "$URL_A"
mx_check "gem push the gem used for removal (1.1.0)" publish p-rm2 "$RM" 1.1.0 "$URL_A"
project c-rm "$SRC_A" "$(gem_line "$RM" '= 1.0.0')"
mx_check "bundle install a project pinned to the version that will be removed" install c-rm
rm_pinned() { clean_home "$1"; rm -rf "${WORK:?}/c-rm/vendor"; install c-rm; } # NAME
remove_rm() { [ "$(admin DELETE "${T}/registries/${REG_A}/rubygems-gems/${RM}/1.0.0")" = 200 ]; }
mx_check "admin removal of the version answers 200" remove_rm
mx_check "the removed version's download is a 404" http 404 "${URL_A}/gems/${RM}-1.0.0.gem"
mx_check_fails "a pinned lockfile install of the removed version fails on a clean cache" 'no longer be found|has removed it|could not find|404' rm_pinned rm1
removed_marked() { versions "$URL_A" | grep -q "^${RM} -1.0.0,1.1.0 "; }
mx_check "versions marks the removed version with -" removed_marked
restore_rm() { [ "$(admin POST "${T}/registries/${REG_A}/rubygems-gems/${RM}/1.0.0/restore" '{"reason":"matrix"}')" = 200 ]; }
mx_check "the admin restore route restores the version" restore_rm
rm_pinned_ok() { rm_pinned rm2 >/dev/null && runs c-rm "$RM" 1.0.0; }
mx_check "after the restore the pinned lockfile installs on a clean cache" rm_pinned_ok
restored_unmarked() { versions "$URL_A" | grep -q "^${RM} 1.0.0,1.1.0 "; }
mx_check "the restored version is no longer marked in versions" restored_unmarked

# ------------------------------------------------- independent hosted names
mx_check "gem push the same gem name to hosted registry B (2.0.0)" publish p-plainb "$PLAIN" 2.0.0 "$URL_B"
independent() {
  versions "$URL_B" | grep -q "^${PLAIN} 2.0.0 " && versions "$URL_A" | grep -q "^${PLAIN} 1.0.0,1.1.0 "
}
mx_check "the same name in two hosted registries is two independent gems" independent
b_install() {
  project c-b "$SRC_B" "$(gem_line "$PLAIN" '>= 0')"
  install c-b && runs c-b "$PLAIN" 2.0.0 && lock_remote c-b "$URL_B"
}
mx_check "a project built from registry B gets B's version and records B's address" b_install

# ------------------------------------------------------------------- mirror
mirror_install_n() {
  project c-mn "$SRC_M" "$(gem_line "$UPN" '>= 0')"
  install c-mn && lock_remote c-mn "$URL_M" && ruby_run "cd c-mn && bundle exec ruby -e 'require \"${UPN}\"; puts MXUP'" | grep -q '^upstream$'
}
mirror_install_c() {
  project c-mc "$SRC_C" "$(gem_line "$UPC" '>= 0')"
  install c-mc && lock_remote c-mc "$URL_C"
}
mx_check "bundle install through the mirror without a credential, lockfile under /rubygems/<mirror>/" mirror_install_n
mx_check "bundle install through the mirror with an upstream credential" mirror_install_c
no_auth_seen() { ! fake_requests | jq -r '.[]' | grep -E "/(info|gems)/${UPN}" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the fake no Authorization header" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -q "^GET /info/${UPC} auth=yes" || { echo "the info request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /gems/${UPC}-1.0.0.gem auth=yes" || { echo "the gem request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to its upstream" credential_seen
only_upstream_gets_it() { # the client's kurra token never reaches the upstream
  ! fake_requests | jq -r '.[]' | grep -q "${MX_TOKEN}"
}
mx_check "the client's own token never reaches the upstream" only_upstream_gets_it
mirror_push_refused() { publish p-mirror "$PLAIN" 3.0.0 "$URL_M"; }
mx_check_fails "the mirror refuses a gem push" '405|403|not allowed|read-only|mirror' mirror_push_refused

# ------------------------------------------------------- ever-hosted deny
cache_shadow() {
  project c-sh-pre "$SRC_M" "$(gem_line "$SHADOW" '>= 0')"
  install c-sh-pre && ruby_run "cd c-sh-pre && bundle list" | grep -q "$SHADOW"
}
mx_check "the mirror serves, and caches, a public name before a hosted registry pushes it" cache_shadow
mx_check "gem push that name to hosted registry B (override recorded)" publish p-shadow "$SHADOW" 5.0.0 "$URL_B"
shadow_denied() {
  local slug base
  for slug in "$SM" "$SC" rubygems; do
    base="${MX_BASE}/rubygems/${slug}"
    http 403 "${base}/info/${SHADOW}" || return 1
    http 403 "${base}/gems/${SHADOW}-1.0.0.gem" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry pushed: info and the cached gem" shadow_denied
shadow_not_listed() { ! versions "$URL_M" | grep -q "^${SHADOW} "; }
mx_check "the mirror's versions document no longer lists the name" shadow_not_listed
shadow_bundle() {
  project c-sh-post "$SRC_M" "$(gem_line "$SHADOW" '>= 0')"
  clean_home shadow
  install c-sh-post
}
mx_check_fails "bundle install through the mirror stops for that name" 'could not find|403|reserved' shadow_bundle

# -------------------------------------------------------------- oversize
big_push() {
  mkgem p-big "$BIG" 1.0.0
  cp "$WORK/big.bin" "$WORK/p-big/lib/blob.bin"
  printf 'Gem::Specification.new do |s|\n  s.name = "%s"\n  s.version = "1.0.0"\n  s.summary = "matrix"\n  s.authors = ["matrix"]\n  s.files = ["lib/%s.rb", "lib/blob.bin"]\nend\n' \
    "$BIG" "${BIG//-/_}" >"$WORK/p-big/${BIG}.gemspec"
  ruby_run "cd p-big && gem build ${BIG}.gemspec" && push p-big "$BIG" 1.0.0 "$URL_A"
}
mx_check_fails "gem push of a ~2 MiB gem is rejected with 413 (the stack sets 1 MiB)" '413|too large|Payload' big_push
mx_check "the rejected oversize gem was not stored (404)" http 404 "${URL_A}/info/${BIG}"

# ================================================================ delivery mode
# Hosted registry A (PLAIN 1.0.0, ORIG_SHA; c-a is its locked project) and the
# mirror (UPN 1.0.0; c-mn is its locked project).
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="${URL_A}/gems/${PLAIN}-1.0.0.gem"
DLV_MIRROR_URL="${URL_M}/gems/${UPN}-1.0.0.gem"
DLV_UPSTREAM_SHA="$(curl -sf "http://localhost:${FAKE_PORT}/gems/${UPN}-1.0.0.gem" | sha256)"
dl_known() { [ -n "$ORIG_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the reference hashes are known" dl_known
mx_skip "delivery (gem): proxy and redirect, hosted and mirror" "gem install needs the Marshal indexes (specs.4.8), which kurra does not serve; Bundler is the client of these registries"

# dl_bundle DIR: Bundler installs the project's locked gems on an empty
# Bundler cache and gem directory, and the gem loads.
dl_bundle() { # DIR GEM CONSTANT EXPECTED
  local out
  pinned_clean "dl$RANDOM$RANDOM" "$1" || return 1
  out="$(ruby_run "cd $1 && bundle exec ruby -e 'require \"${2//-/_}\"; puts $3'")" || return 1
  [ "$out" = "$4" ] || { echo "got '${out}', expected '$4'"; return 1; }
}
mx_check "delivery proxy: bundler installs a hosted gem, storage untouched" mx_dlv_proxy "$REG_A" dl_bundle c-a "$PLAIN" MXVAL "${PLAIN}@1.0.0"
mx_check "delivery proxy: bundler installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_bundle c-mn "$UPN" MXUP upstream
mx_check "delivery redirect: the hosted gem answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's gem answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_TOKEN}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "${URL_A}/versions" && http 200 "${URL_A}/info/${PLAIN}" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: versions and info stream (200) and an unauthenticated gem GET is 401" dl_streams
mx_check "delivery redirect: the hosted gem's bytes through the redirect are what gem built" mx_dlv_bytes "$ORIG_SHA" -H "Authorization: ${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's gem bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_TOKEN}" "$DLV_MIRROR_URL"
mx_check "delivery redirect: bundler installs a hosted gem from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_bundle c-a "$PLAIN" MXVAL "${PLAIN}@1.0.0"
mx_check "delivery redirect: bundler installs through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_bundle c-mn "$UPN" MXUP upstream

# ============================================================ blocked versions
# A manually blocked version stays in the console, its download is refused with
# 451, and the compact index drops it from info and yanks it in versions.
BLK="mxr${RUNID}-blk"
mx_on_exit "mx_unblock rubygems true '${BLK}' 1.1.0"
publish p-blk1 "$BLK" 1.0.0 "$URL_A" >/dev/null 2>&1 || fail_setup "push ${BLK} 1.0.0"
publish p-blk2 "$BLK" 1.1.0 "$URL_A" >/dev/null 2>&1 || fail_setup "push ${BLK} 1.1.0"
blk_resolves() { # NAME REQ WANT: a fresh bundle install of REQ locks WANT
  clean_home "$1"
  project "c-blk-$1" "$SRC_A" "$(gem_line "$BLK" "$2")"
  install "c-blk-$1" >/dev/null && runs "c-blk-$1" "$BLK" "$3"
}
mx_check "blocked: a requirement of >= 1.0 installs 1.1.0 before the block" blk_resolves pre '>= 1.0' 1.1.0
blk_set() { [ "$(mx_block rubygems true "$BLK" 1.1.0)" = 201 ]; }
blk_clear() { [ "$(mx_unblock rubygems true "$BLK" 1.1.0)" = 204 ]; }
mx_check "blocked: block 1.1.0" blk_set
mx_check "blocked: a requirement of >= 1.0 now installs 1.0.0" blk_resolves mid '>= 1.0' 1.0.0
blk_pin() { clean_home pin; project c-blk-pin "$SRC_A" "$(gem_line "$BLK" '= 1.1.0')"; install c-blk-pin; }
mx_check_fails "blocked: an exact requirement on 1.1.0 cannot be resolved" 'could not find|not find gem' blk_pin
blk_download() { http 451 "${URL_A}/gems/${BLK}-1.1.0.gem"; }
mx_check "blocked: the gem download is 451" blk_download
blk_download_body() { mx_curl -H "Authorization: ${MX_TOKEN}" "${URL_A}/gems/${BLK}-1.1.0.gem" | grep -q "$MX_BLOCK_REASON"; }
mx_check "blocked: the 451 body carries the reason" blk_download_body
blk_info() { info "$URL_A" "$BLK" | grep -q '^1.0.0 ' && ! info "$URL_A" "$BLK" | grep -q '^1.1.0 '; }
mx_check "blocked: info lists 1.0.0 and leaves out 1.1.0" blk_info
md5_of() { if command -v md5sum >/dev/null; then md5sum; else md5 -r; fi | awk '{print $1}'; }
blk_versions() {
  local line
  line="$(versions "$URL_A" | grep "^${BLK} ")"
  printf '%s' "$line" | grep -q "^${BLK} 1.0.0,-1.1.0 " || { echo "versions line: $line"; return 1; }
  [ "$(printf '%s' "$line" | awk '{print $3}')" = "$(info "$URL_A" "$BLK" | md5_of)" ] || { echo "versions md5 differs from info: $line"; return 1; }
}
mx_check "blocked: versions yanks 1.1.0 with an md5 matching info" blk_versions
mx_check "blocked: unblock 1.1.0" blk_clear
mx_check "blocked: after the unblock a requirement of >= 1.0 installs 1.1.0 again" blk_resolves post '>= 1.0' 1.1.0

# The mirror's gem is overridden apart from a hosted one; its only version is
# left out of info and yanked in versions.
mx_on_exit "mx_unblock rubygems false '${UPN}' 1.0.0"
mblk_set() { [ "$(mx_block rubygems false "$UPN" 1.0.0)" = 201 ]; }
mblk_clear() { [ "$(mx_unblock rubygems false "$UPN" 1.0.0)" = 204 ]; }
mblk_bundle() { # NAME
  clean_home "$1"
  project "c-mblk-$1" "$SRC_M" "$(gem_line "$UPN" '>= 0')"
  install "c-mblk-$1"
}
mx_check "blocked mirror: block the upstream gem's 1.0.0" mblk_set
mblk_info() { ! info "$URL_M" "$UPN" | grep -q '^1.0.0 '; }
mx_check "blocked mirror: info leaves out 1.0.0" mblk_info
mblk_versions() {
  local line
  # The upstream's own line passes through; the yank line after it wins.
  line="$(versions "$URL_M" | grep "^${UPN} " | tail -n 1)"
  printf '%s' "$line" | grep -q "^${UPN} -1.0.0 " || { echo "versions line: $line"; return 1; }
  [ "$(printf '%s' "$line" | awk '{print $3}')" = "$(info "$URL_M" "$UPN" | md5_of)" ] || { echo "versions md5 differs from info: $line"; return 1; }
}
mx_check "blocked mirror: versions yanks 1.0.0 with an md5 matching info" mblk_versions
mx_check_fails "blocked mirror: bundler cannot resolve the gem" 'could not find|not find gem' mblk_bundle mid
mblk_download() { http 451 "${URL_M}/gems/${UPN}-1.0.0.gem"; }
mx_check "blocked mirror: the gem download is 451" mblk_download
mblk_download_body() { mx_curl -H "Authorization: ${MX_TOKEN}" "${URL_M}/gems/${UPN}-1.0.0.gem" | grep -q "$MX_BLOCK_REASON"; }
mx_check "blocked mirror: the 451 body carries the reason" mblk_download_body
mx_check "blocked mirror: unblock 1.0.0" mblk_clear
mblk_back() {
  mblk_bundle post >/dev/null && ruby_run "cd c-mblk-post && bundle exec ruby -e 'require \"${UPN}\"; puts MXUP'" | grep -q '^upstream$'
}
mx_check "blocked mirror: after the unblock bundler installs the gem through the mirror again" mblk_back

mx_finish
