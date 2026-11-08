#!/usr/bin/env bash
# apt repositories against hosted and mirror registries, with the real apt of
# Debian 12 (apt 2.6, gpgv) and Debian 13 (apt 3.0, sqv) in containers. Each run
# creates five hosted registries (three with tenant signing) and three mirrors
# (one with an upstream credential, one of a flat repository) of a throwaway
# fake archive made by apt-ftparchive: nothing reaches a public mirror. Packages
# are built with dpkg-deb in a tools container, which also holds the signing
# keys; kurra only ever sees the public keys. The two clients live in
# containers for the whole run, so a check can look at the lists apt kept.
#   hosted, signed: the tenant fetches the pending Release, signs it outside
#     kurra and uploads Release.gpg and InRelease; apt installs with the
#     tenant's key in signed-by, by name and pinned, upgrades, and finds an
#     older version in an index it already holds after a newer one was listed;
#     a wrong key, an unsigned repository and a registry that was never signed
#     are refused; a registry with only Release.gpg works through apt's
#     fallback; the same Release is a Hit on the second update
#   by-hash: the Release says Acquire-By-Hash and apt fetches its indexes by
#     hash; the previous index stays available by hash after a change
#   Valid-Until: set per registry; apt refuses a Release it considers expired
#   pdiffs and sources: Packages.diff is a 404 and apt updates without it;
#     no Sources index, so apt-get source finds nothing; a flat repository
#     (a "./" line) is not served by a hosted registry
#   pool files: HEAD, Range, If-None-Match, and apt resuming a partial
#     download; the stored bytes equal what dpkg-deb made
#   Release: ETag, Last-Modified and conditional requests, also when two
#     changes land in the same second
#   writes: duplicates, older versions, other bytes, .udeb, .dsc, strict mode,
#     the license and the oversize limit; a supersede is not a removal
#   mirrors: apt installs through a mirror with and without a credential (sent
#     to the upstream's own host only, never the host a package is redirected
#     to, never the client's token); by-hash files are cached after their hash
#     is checked; a flat upstream is served under "./"; a name a hosted
#     registry published is a 403 on download, which aborts the install unless
#     the name is pinned to the hosted repository
#   removal: an administrator removes a package, its file is a 404 at once, a
#     pinned install fails (also from an index apt already holds), the same
#     version cannot be uploaded again, restore brings it back after the tenant
#     signs the new snapshot, purge deletes the file for good, and the same
#     name in another registry is not touched
#   public names: uploading a name a mirror already lists is refused until an
#     administrator records an override
# A removed package can never be uploaded again, so each run leaves uniquely
# named packages on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

D12_IMG="debian:12-slim"
D13_IMG="debian:13-slim"
TOOLS_IMG="kurra-matrix-apttools:dev"
PY_IMG="python:3-alpine"
mx_pull "$D12_IMG"
mx_pull "$D13_IMG"
mx_pull "$PY_IMG"
docker build -q -t "$TOOLS_IMG" -f tests/scripts/matrix/files/apt-tools.Dockerfile tests/scripts/matrix/files >/dev/null
mx_on_exit "docker rmi '${TOOLS_IMG}'"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
mx_on_exit "docker run --rm -v '${WORK}:/work' --entrypoint sh alpine/socat -c 'rm -rf /work/* /work/.[!.]*'"
T="/api/v1/tenants/${MX_TENANT_ID}"
FILES="${PWD}/tests/scripts/matrix/files"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-apt-a-${RUNID}"  # hosted, tenant signing, Release.gpg and InRelease
SB="mx-apt-b-${RUNID}"  # hosted, unsigned
SG="mx-apt-g-${RUNID}"  # hosted, tenant signing, Release.gpg only
SV="mx-apt-v-${RUNID}"  # hosted, tenant signing, Valid-Until
SU="mx-apt-u-${RUNID}"  # hosted, never signed
SM="mx-apt-m-${RUNID}"  # mirror
SC="mx-apt-c-${RUNID}"  # mirror with an upstream credential
SF="mx-apt-f-${RUNID}"  # mirror of a flat repository
NS="mxapt${RUNID}"
PLAIN="${NS}-plain"
LIB="${NS}-lib"
APP="${NS}-app"
STRICT="mxz${RUNID}-strict"
GPGP="${NS}-gpgonly"
VUP="${NS}-valid"
UNS="${NS}-unsigned"
BIG="${NS}-big"
DI="${NS}-di"
RMP="${NS}-rem"  # removed, restored
RMQ="${NS}-purge" # removed, purged
BLK="${NS}-blk"   # two versions, the newer blocked
SHADOW="mxshadow${RUNID}-pub"
UPN="mxup${RUNID}-n"
UPC="mxup${RUNID}-c"
UPF="far-mxup${RUNID}"
UPL="mxup${RUNID}-flat"
BASE="${MX_BASE}"
UPSTREAM_CRED_AUTH="Basic $(printf 'matrix:matrix-upstream-secret' | base64 | tr -d '\n')"

# Build every package, the upstream repositories and the signing keys in one
# tools container.
mkdir -p "$WORK/debs" "$WORK/up" "$WORK/pub" "$WORK/secret"
prep() {
  docker run --rm --name "kurra-matrix-aptprep-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    -v "${WORK}:/work" -v "${FILES}:/files:ro" "$TOOLS_IMG" bash -c "
set -e
. /files/apt-build.sh
D=/work/debs
build \$D ${PLAIN} 1.0-1
build \$D ${PLAIN} 1.1-1
build \$D ${PLAIN} 0.9-1
TAG=-other build /work/debs-other ${PLAIN} 1.0-1
build \$D ${LIB} 1.0-1
DEPENDS=${LIB} build \$D ${APP} 1.0-1
build \$D ${STRICT} 1.0-1
build \$D ${GPGP} 1.0-1
build \$D ${VUP} 1.0-1
build \$D ${UNS} 1.0-1
build \$D ${SHADOW} 1.0-1
build \$D ${PLAIN}b 2.0-1
BIGBYTES=2097152 build \$D ${BIG} 1.0-1
build \$D ${DI} 1.0-1
build \$D ${RMP} 1.0-1
build \$D ${RMQ} 1.0-1
build \$D ${BLK} 1.0-1
build \$D ${BLK} 2.0-1
cp \$D/${DI}_1.0-1_all.deb \$D/${DI}_1.0-1_all.udeb
printf 'Format: 1.0\nSource: ${NS}\nVersion: 1.0-1\n' >\$D/${NS}_1.0-1.dsc

export GNUPGHOME=\$(mktemp -d)
for k in tenant other upstream; do
  gpg --batch --passphrase '' --quick-generate-key \"matrix \$k ${RUNID} <matrix@kurra.test>\" rsa3072 sign never 2>/dev/null
  fpr=\$(gpg --batch --list-keys --with-colons \"matrix \$k ${RUNID}\" | awk -F: '/^fpr/ {print \$10; exit}')
  gpg --export --armor \"\$fpr\" >/work/pub/\$k.asc
  gpg --export-secret-keys --armor \"\$fpr\" >/work/secret/\$k.asc
done

# The upstream: a signed archive with one suite, and a flat repository.
U=/work/up
P=\$U/pool/main
build \$P/m/${UPN} ${UPN} 1.0-1
build \$P/m/${UPC} ${UPC} 1.0-1
build \$P/f/${UPF} ${UPF} 1.0-1
TAG=-upstream build \$P/m/${SHADOW} ${SHADOW} 9.0-1
for a in amd64 arm64; do
  index_pool \$U pool \$U/dists/stable/main/binary-\$a
  by_hash \$U/dists/stable/main/binary-\$a
done
write_release \$U/dists/stable stable 'amd64 arm64'
sign_release \$U/dists/stable 'matrix upstream ${RUNID}'
mkdir -p \$U/flat
build \$U/flat ${UPL} 1.0-1
index_pool \$U/flat . \$U/flat
by_hash \$U/flat
write_release \$U/flat flat 'amd64 arm64'
sign_release \$U/flat 'matrix upstream ${RUNID}'
chown -R $(id -u):$(id -g) /work
"
}
prep || fail_setup "could not build the packages and the upstream"
[ -s "$WORK/pub/tenant.asc" ] || fail_setup "no signing key"
chmod -R u+rwX "$WORK"

# The fake upstream, and a second instance on another port that the
# upstream redirects the far package to.
start_fake() { # NAME [REDIRECT_BASE] -> host port
  local ct="kurra-matrix-fakeapt-$1-${MX_RUN}"
  docker run -d --name "$ct" --label "kurra-matrix=${MX_RUN}" -p 8080 \
    -v "${FILES}/fake-apt-repo.py:/fake.py:ro" \
    -v "${WORK}/up:/up:ro" "$PY_IMG" python /fake.py 8080 /up ${2:+"$2"} >/dev/null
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
FAR_PORT="$(start_fake far)"
FAKE_PORT="$(start_fake repo "http://host.docker.internal:${FAR_PORT}")"
wait_fake "$FAR_PORT" || fail_setup "fake far host did not start"
wait_fake "$FAKE_PORT" || fail_setup "fake apt archive did not start"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests" | jq -r '.[]'; }
far_requests() { curl -sf "http://localhost:${FAR_PORT}/__requests" | jq -r '.[]'; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-apt-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
ARCHS='"architectures":["amd64","arm64"]'
REG_A="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"hosted\",\"slug\":\"${SA}\",\"settings\":{\"signing\":\"tenant\",${ARCHS},\"origin\":\"mxcorp${RUNID}\"}}")"
REG_B="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"hosted\",\"slug\":\"${SB}\",\"settings\":{${ARCHS}}}")"
REG_G="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"hosted\",\"slug\":\"${SG}\",\"settings\":{\"signing\":\"tenant\",${ARCHS}}}")"
REG_V="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"hosted\",\"slug\":\"${SV}\",\"settings\":{\"signing\":\"tenant\",${ARCHS},\"valid_until_days\":1}}")"
REG_U="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"hosted\",\"slug\":\"${SU}\",\"settings\":{\"signing\":\"tenant\",${ARCHS}}}")"
REG_M="$(create_registry "{\"ecosystem\":\"apt\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"apt\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null
create_registry "{\"ecosystem\":\"apt\",\"kind\":\"mirror\",\"slug\":\"${SF}\",\"upstream_url\":\"${UPSTREAM_URL}/flat\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "${NS}-*")" = 201 ] || fail_setup "reserve ${NS}-*"
# Only A runs in strict mode; the others upload names A also uses.
for r in "$REG_B" "$REG_G" "$REG_V" "$REG_U"; do
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${r}")" = 200 ] \
    || fail_setup "turn strict mode off on ${r}"
done
register_key() { # REGISTRY
  [ "$(jq -Rs '{public_key: ., label: "matrix"}' <"$WORK/pub/tenant.asc" |
    mx_api -o /dev/null -w '%{http_code}' -X POST -d @- "${T}/registries/$1/signing-keys")" = 201 ] \
    || fail_setup "register the signing key on $1"
}
for r in "$REG_A" "$REG_G" "$REG_V"; do register_key "$r"; done
# Registry U's signing needs a key before the first signature is accepted, and
# the matrix never signs it: it stays pending and serves nothing.

# ----------------------------------------------------------------- helpers
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
authed() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$@"; }
http() { mx_status "$1" -H "Authorization: ${MX_BASIC}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
debfile() { echo "$WORK/debs/$1_$2_all.deb"; } # NAME VERSION
pool_url() { # SLUG NAME VERSION -> the URL a hosted pool file has
  local p="${2:0:1}"
  case "$2" in lib*) p="${2:0:4}" ;; esac
  echo "${BASE}/apt/$1/pool/${p}/$2/$2_$3_all.deb"
}
dist_url() { echo "${BASE}/apt/$1/dists/${2:-stable}/${3:-Release}"; } # SLUG [SUITE] [FILE]

upload() { # REGISTRY FILE [FIELD] -> HTTP status; the body lands in $WORK/last.json
  mx_api_form -o "$WORK/last.json" -w '%{http_code}' -F suite=stable -F component=main -F "${3:-deb}=@$2" "${T}/registries/$1/apt-packages"
}
upload_ok() {
  local got
  got="$(upload "$@")"
  [ "$got" = 201 ] || { echo "upload answered ${got}: $(cat "$WORK/last.json")"; return 1; }
}
upload_expect() { # EXPECTED REGISTRY FILE [REGEX]
  local want="$1" re="${4:-}" got
  got="$(upload "$2" "$3")"
  [ "$got" = "$want" ] || { echo "upload answered ${got}, expected ${want}: $(cat "$WORK/last.json")"; return 1; }
  [ -z "$re" ] || grep -Eqi "$re" "$WORK/last.json" || { echo "body did not match /${re}/: $(cat "$WORK/last.json")"; return 1; }
}
# sign REGISTRY [both|gpg|other]: sign the pending Release of suite stable with
# the tenant's key (or the key kurra does not know) and upload the signatures.
sign() {
  local reg="$1" mode="${2:-both}" key=tenant rev out
  [ "$mode" != other ] || { key=other; mode=both; }
  mx_api_form -o "$WORK/pending.release" -D "$WORK/pending.hdr" "${T}/registries/${reg}/apt/suites/stable/pending-release" >/dev/null
  grep -q '^Origin:' "$WORK/pending.release" || { echo "no pending Release"; cat "$WORK/pending.release"; return 1; }
  rev="$(awk 'BEGIN{IGNORECASE=1} /^x-kurra-snapshot-revision:/ {gsub(/\r/,""); print $2}' "$WORK/pending.hdr")"
  docker run --rm --label "kurra-matrix=${MX_RUN}" -v "${WORK}:/work" "$TOOLS_IMG" bash -c "
set -e
export GNUPGHOME=\$(mktemp -d)
gpg --batch --import /work/secret/${key}.asc 2>/dev/null
cd /work
gpg --batch --yes --digest-algo SHA512 --armor --detach-sign -o pending.gpg pending.release
gpg --batch --yes --digest-algo SHA512 --clearsign -o pending.inrelease pending.release
chown $(id -u):$(id -g) pending.gpg pending.inrelease"
  local forms=(-F "release_gpg=@$WORK/pending.gpg")
  [ "$mode" = gpg ] || forms+=(-F "in_release=@$WORK/pending.inrelease")
  out="$(mx_api_form -o "$WORK/signed.json" -w '%{http_code}' -X PUT "${forms[@]}" \
    "${T}/registries/${reg}/apt/suites/stable/pending-release/signature?revision=${rev}")"
  [ "$out" = 200 ] || { echo "signature answered ${out}: $(cat "$WORK/signed.json")"; return 1; }
}
# publish REGISTRY NAME VERSION [SIGNMODE]: upload, and sign unless SIGNMODE is none.
publish() {
  upload_ok "$1" "$(debfile "$2" "$3")" || return 1
  [ "${4:-both}" = none ] || sign "$1" "${4:-both}"
}

# The clients: one long-lived container per Debian release. client CONF SCRIPT
# runs SCRIPT after configuring apt with CONF (see apt-client-boot.sh).
start_client() { # NAME IMAGE
  docker run -d --name "kurra-matrix-apt$1-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    --network "container:${MX_NS}" \
    -v "${MX_ROOT}/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
    -v "${WORK}/pub:/work:ro" -v "${FILES}:/files:ro" "$2" sleep 7200 >/dev/null
}
start_client 12 "$D12_IMG"
start_client 13 "$D13_IMG"
CLIENT=12 # which container client() runs in
client() { # CONF SCRIPT
  docker exec -e DEBIAN_FRONTEND=noninteractive -e "CONF=$1" -e "BASE=${BASE}" -e "TOKEN=${MX_TOKEN}" -e "CK_KEEP=${CK_KEEP:-}" \
    "kurra-matrix-apt${CLIENT}-${MX_RUN}" bash -c ". /files/apt-client-boot.sh; set -e; $2"
}
conf() { printf '%s|%s|%s|%s\n' "$1" "${2:-tenant.asc}" "${3:-stable}" "${4-main}"; } # SLUG [KEY [SUITE [COMP]]]
FLAT='./'
DEBUG='-o Debug::Acquire::https=true'

both() { # DESCRIPTION CHECKFN ARGS...: run a check against both clients
  local d="$1" fn="$2" v
  shift 2
  for v in 12 13; do
    CLIENT=$v
    mx_check "[debian ${v}] ${d}" "$fn" "$@"
  done
}
both_fails() { # DESCRIPTION REGEX CHECKFN ARGS...
  local d="$1" re="$2" fn="$3" v
  shift 3
  for v in 12 13; do
    CLIENT=$v
    mx_check_fails "[debian ${v}] ${d}" "$re" "$fn" "$@"
  done
}

marker() { echo "/usr/share/kurra-matrix/$1"; }
# installs CONF SPEC NAME WANT: update, install SPEC and read its marker file.
installs() {
  local got
  got="$(client "$1" "apt-get update -q >/dev/null; apt-get install -y -q --no-install-recommends $2 >/dev/null; cat $(marker "$3")" 2>&1)" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$(printf '%s' "$got" | tail -n 1)" = "$4" ] || { echo "got '${got}', expected '${4}'"; return 1; }
}
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
update_out() { client "$1" "apt-get update $DEBUG 2>&1"; } # CONF

# --------------------------------------------------------------- versions
CLIENT=12
mx_check "apt of debian 12 is apt 2.6" expect_output '^apt 2\.6' client "" "apt-get --version"
CLIENT=13
mx_check "apt of debian 13 is apt 3.0" expect_output '^apt 3\.' client "" "apt-get --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg g "$SG" --arg v "$SV" --arg u "$SU" --arg m "$SM" --arg c "$SC" --arg f "$SF" '
    [.data[] | select(.ecosystem == "apt") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$g] == "hosted" and .[$v] == "hosted" and .[$u] == "hosted"
      and .[$m] == "mirror" and .[$c] == "mirror" and .[$f] == "mirror"' >/dev/null
}
mx_check "five hosted registries and three mirrors exist through the admin API" registries_listed
wrong_token() { MX_TOKEN=not-a-token update_out "$(conf "$SA")"; }
both_fails "apt with a wrong token is rejected" '401|unauthorized' wrong_token
mx_check "a repository file without credentials is a 401 with a Basic challenge" \
  expect_output 'WWW-Authenticate: Basic' mx_curl -s -D - -o /dev/null "$(dist_url "$SA")"

# --------------------------------------------- hosted registry A: signing
mx_check "upload the first version (1.0-1)" upload_ok "$REG_A" "$(debfile "$PLAIN" 1.0-1)"
nothing_before_signing() { http 404 "$(dist_url "$SA")" && http 404 "$(dist_url "$SA" stable InRelease)"; }
mx_check "a registry with tenant signing serves nothing until the tenant signs (404)" nothing_before_signing
mx_check "the tenant signs the pending Release and kurra accepts both signatures" sign "$REG_A"
update_ok() { expect_output 'Get:|Hit:' update_out "$(conf "$1" "${2:-tenant.asc}")"; }
both "apt-get update verifies the tenant-signed Release with signed-by" update_ok "$SA"
both "apt installs the pinned version" installs "$(conf "$SA")" "${PLAIN}=1.0-1" "$PLAIN" "${PLAIN}@1.0-1"
wrong_key() { update_out "$(conf "$SA" other.asc)"; }
both_fails "a key kurra never registered in signed-by is refused" 'NO_PUBKEY|not signed|signature|verif' wrong_key
both "trusted=yes accepts the repository without a key" update_ok "$SA" trusted
second_update_is_hit() {
  client "$(conf "$SA")" "apt-get update -q >/dev/null"
  CK_KEEP=1 client "$(conf "$SA")" "apt-get update $DEBUG 2>&1 | grep -E '^Hit:.*(InRelease|stable)'" >/dev/null
}
both "a second apt-get update is a Hit on the unchanged Release" second_update_is_hit
indexes_by_hash() {
  local out
  out="$(update_out "$(conf "$SA")")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eq 'GET /apt/[^ ]*/by-hash/SHA(256|512)/' \
    || { echo "apt did not ask for an index by hash:"; printf '%s\n' "$out" | grep -E 'GET ' ; return 1; }
}
both "apt fetches the indexes by hash (Acquire-By-Hash)" indexes_by_hash
urls_have_prefix() {
  local out
  out="$(client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get install --print-uris -y ${PLAIN} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "'${BASE}/apt/${SA}/pool/" || { echo "no URL under ${BASE}/apt/${SA}/pool/:"; printf '%s\n' "$out"; return 1; }
}
both "the package URL apt prints is under /apt/<slug>/pool/" urls_have_prefix

# ---------------------------------------------------------- Release data
release_text() { authed "$(dist_url "$1" stable Release)"; }
release_fields() {
  local r
  r="$(release_text "$SA")"
  printf '%s' "$r" | grep -q '^Acquire-By-Hash: yes' || { echo "no Acquire-By-Hash"; return 1; }
  printf '%s' "$r" | grep -q "^Origin: mxcorp${RUNID}" || { echo "origin is not the configured one"; return 1; }
  printf '%s' "$r" | grep -q '^Architectures: amd64 arm64' || { echo "architectures"; return 1; }
  printf '%s' "$r" | grep -q '^SHA512:' || { echo "no SHA512 checksums"; return 1; }
  ! printf '%s' "$r" | grep -q '^Valid-Until:' || { echo "a Release with no valid_until_days has Valid-Until"; return 1; }
}
mx_check "the Release names Acquire-By-Hash, the configured Origin, the architectures and SHA512, and no Valid-Until" release_fields
index_hash() { # SLUG -> sha256 of binary-amd64/Packages.xz as the Release lists it
  release_text "$1" | awk '/^SHA256:/ {s=1; next} /^[A-Za-z]/ {s=0} s && /main\/binary-amd64\/Packages.xz/ {print $1}'
}
by_hash_is_the_index() {
  local h
  h="$(index_hash "$SA")"
  [ -n "$h" ] || { echo "no hash in the Release"; return 1; }
  [ "$(authed "${BASE}/apt/${SA}/dists/stable/main/binary-amd64/by-hash/SHA256/${h}" | sha256)" = "$h" ]
}
mx_check "an index file is served by hash and its bytes hash to the name" by_hash_is_the_index
key_served() { authed "${BASE}/apt/${SA}/key.pgp" | grep -q 'BEGIN PGP PUBLIC KEY BLOCK'; }
mx_check "key.pgp serves the registered public key, armored" key_served

# --------------------------------------------------- validators and ranges
validators_on_release() {
  local etag lm
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  lm="$(mx_header last-modified -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  [ -n "$etag" ] && [ -n "$lm" ] || { echo "ETag '${etag}' Last-Modified '${lm}'"; return 1; }
  http 304 -H "If-None-Match: ${etag}" "$(dist_url "$SA")" || return 1
  http 304 -H "If-Modified-Since: ${lm}" "$(dist_url "$SA")" || return 1
  http 200 -H 'If-None-Match: "something-else"' "$(dist_url "$SA")" || return 1
  http 200 -I "$(dist_url "$SA")"
}
mx_check "Release has an ETag and Last-Modified, answers 304 to If-None-Match and If-Modified-Since, and HEAD" validators_on_release
mx_check "Release.gpg and InRelease are served" http 200 "$(dist_url "$SA" stable Release.gpg)"
mx_check "InRelease is the tenant's cleartext signed copy" expect_output 'BEGIN PGP SIGNED MESSAGE' authed "$(dist_url "$SA" stable InRelease)"
POOL1="$(pool_url "$SA" "$PLAIN" 1.0-1)"
stored_is_built() { [ "$(authed "$POOL1" | sha256)" = "$(sha256 <"$(debfile "$PLAIN" 1.0-1)")" ]; }
mx_check "the registry serves the exact bytes dpkg-deb made" stored_is_built
pool_validators() {
  local etag size
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$POOL1")"
  size="$(mx_header content-length -I -H "Authorization: ${MX_BASIC}" "$POOL1")"
  [ -n "$etag" ] || { echo "no ETag"; return 1; }
  [ "$size" = "$(wc -c <"$(debfile "$PLAIN" 1.0-1)" | tr -d ' ')" ] || { echo "HEAD Content-Length ${size}"; return 1; }
  http 200 -I "$POOL1" || return 1
  http 304 -H "If-None-Match: ${etag}" "$POOL1"
}
mx_check "a pool file answers HEAD with its length, has an ETag and answers 304 to If-None-Match" pool_validators
range_ok() {
  [ "$(mx_curl -o /dev/null -w '%{http_code}' -H "Authorization: ${MX_BASIC}" -r 10-99 "$POOL1")" = 206 ] || return 1
  [ "$(authed -r 10-99 "$POOL1" | sha256)" = "$(tail -c +11 "$(debfile "$PLAIN" 1.0-1)" | head -c 90 | sha256)" ]
}
mx_check "a Range request on a pool file answers 206 with exactly those bytes" range_ok
resume_partial() {
  local deb out
  deb="${PLAIN}_1.0-1_all.deb"
  out="$(client "$(conf "$SA")" "apt-get update -q >/dev/null
apt-get -q -y --download-only install ${PLAIN}=1.0-1 >/dev/null
mv /var/cache/apt/archives/${deb} /tmp/full.deb
mkdir -p /var/cache/apt/archives/partial
head -c 400 /tmp/full.deb >/var/cache/apt/archives/partial/${deb}
chown _apt /var/cache/apt/archives/partial/${deb}
apt-get -q -y $DEBUG install ${PLAIN}=1.0-1 2>&1
echo
cat $(marker "$PLAIN")")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -qi 'Range: bytes=400-' || { echo "apt did not resume at byte 400:"; printf '%s\n' "$out" | grep -i -E 'range|GET|HTTP/'; return 1; }
  [ "$(printf '%s' "$out" | tail -n 1)" = "${PLAIN}@1.0-1" ]
}
both "apt resumes a partial download with a Range request and finishes the install" resume_partial

# ------------------------------------------------ supersede, upgrade, old index
# Each client first holds the index that lists 1.0-1 only.
install_first() {
  client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get install -y -q ${PLAIN}=1.0-1 >/dev/null; cat $(marker "$PLAIN")" | tail -n 1
}
for v in 12 13; do CLIENT=$v; mx_check "[debian ${v}] install 1.0-1 and keep the index that lists it" expect_output "${PLAIN}@1.0-1" install_first; done
OLD_INDEX="$(index_hash "$SA")"
mx_check "upload the second version (1.1-1) and sign it" publish "$REG_A" "$PLAIN" 1.1-1
mx_check "the superseded 1.0-1 is still served from its pool path (a supersede is not a removal)" http 200 "$POOL1"
old_index_by_hash() { http 200 "${BASE}/apt/${SA}/dists/stable/main/binary-amd64/by-hash/SHA256/${OLD_INDEX}"; }
mx_check "the index that listed 1.0-1 is still available by hash" old_index_by_hash
new_index_differs() { [ "$(index_hash "$SA")" != "$OLD_INDEX" ]; }
mx_check "the new Release lists a different index" new_index_differs
from_old_index() {
  CK_KEEP=1 client "$(conf "$SA")" "apt-get install --reinstall -y -q ${PLAIN}=1.0-1 2>&1 | tail -n 3; cat $(marker "$PLAIN")" | tail -n 1
}
both "apt finishes an install from the old index after the version was superseded" \
  expect_output "${PLAIN}@1.0-1" from_old_index
upgrades() {
  local out
  out="$(CK_KEEP=1 client "$(conf "$SA")" "apt-get update $DEBUG 2>&1; apt-get -y -q upgrade >/dev/null 2>&1; cat $(marker "$PLAIN")")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eq '^Get:.*InRelease' || { echo "the changed Release was not fetched again:"; printf '%s\n' "$out"; return 1; }
  [ "$(printf '%s' "$out" | tail -n 1)" = "${PLAIN}@1.1-1" ] || { printf '%s\n' "$out" | tail -n 3; return 1; }
}
both "apt-get update fetches the changed Release and apt-get upgrade moves 1.0-1 to 1.1-1" upgrades
pinned_old_fails() { client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get install -y ${PLAIN}=1.0-1 2>&1"; }
both_fails "a fresh index no longer lists the superseded version" "Version '1.0-1'|not found" pinned_old_fails
installs_newest() { installs "$(conf "$SA")" "$PLAIN" "$PLAIN" "${PLAIN}@1.1-1"; }
both "apt installs the newest version by name" installs_newest
changed_same_second() { # a changed Release answers 200 to the old Last-Modified
  local lm1 lm2 e1 e2
  lm1="$(mx_header last-modified -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  e1="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  publish "$REG_A" "$LIB" 1.0-1 || return 1
  e2="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  lm2="$(mx_header last-modified -H "Authorization: ${MX_BASIC}" "$(dist_url "$SA")")"
  [ "$e1" != "$e2" ] || { echo "the ETag did not change"; return 1; }
  [ "$lm1" != "$lm2" ] || { echo "Last-Modified did not change: ${lm1}"; return 1; }
  http 200 -H "If-Modified-Since: ${lm1}" "$(dist_url "$SA")" || return 1
  http 304 -H "If-None-Match: ${e2}" "$(dist_url "$SA")"
}
mx_check "a changed Release has a new ETag and Last-Modified and never answers 304 to the old date" changed_same_second
dependency() {
  local out
  out="$(client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get install -y -q ${APP} >/dev/null 2>&1; cat $(marker "$APP") $(marker "$LIB")")" || { printf '%s\n' "$out"; return 1; }
  [ "$out" = "${APP}@1.0-1${LIB}@1.0-1" ] || { echo "got '${out}'"; return 1; }
}
mx_check "upload a package that depends on the one just uploaded" publish "$REG_A" "$APP" 1.0-1
both "apt resolves a Depends between hosted packages" dependency
every_arch() { # an architecture-independent package is in every declared architecture's index
  local a
  for a in amd64 arm64; do
    authed "${BASE}/apt/${SA}/dists/stable/main/binary-${a}/Packages" | grep -q "^Package: ${PLAIN}\$" || { echo "${PLAIN} missing from binary-${a}"; return 1; }
  done
}
mx_check "an Architecture: all package is listed in the index of each declared architecture" every_arch

# ------------------------------------------------------------- pdiffs, sources
pdiff_absent() {
  http 404 "${BASE}/apt/${SA}/dists/stable/main/binary-amd64/Packages.diff/Index" || return 1
  http 404 "${BASE}/apt/${SA}/dists/stable/main/binary-amd64/Packages.diff/Index" || return 1
  local out
  out="$(client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get update $DEBUG -o Acquire::PDiffs=true 2>&1")" || { printf '%s\n' "$out"; return 1; }
  ! printf '%s' "$out" | grep -q 'Packages.diff' || { echo "apt asked for a pdiff"; return 1; }
}
both "pdiffs are not served (404) and apt updates without asking for one" pdiff_absent
no_sources() {
  local out
  out="$(client "$(conf "$SA")" "sed 's/^deb /deb-src /' /etc/apt/sources.list.d/kurra.list >>/etc/apt/sources.list.d/kurra.list; apt-get update -q 2>&1; apt-get source ${PLAIN} 2>&1")" && { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi 'no source|any source|deb-src|Unable to find a source' || { printf '%s\n' "$out"; return 1; }
}
both "there is no Sources index: apt-get source finds nothing for a deb-src line" no_sources
no_source_index() { ! release_text "$SA" | grep -Eq 'Sources|debian-installer'; }
mx_check "the Release lists no Sources or debian-installer index" no_source_index
flat_refused() { update_out "$(conf "$SA" tenant.asc "$FLAT" "")"; }
both_fails "a flat repository (a ./ line) is not served by a hosted registry" 'Release file|404|Not Found' flat_refused

# ------------------------------------------------------- unsigned registries
mx_check "upload to the registry that is never signed" upload_ok "$REG_U" "$(debfile "$UNS" 1.0-1)"
unsigned_pending() { http 404 "$(dist_url "$SU")"; }
mx_check "a registry whose Release was never signed serves no Release (404)" unsigned_pending
unsigned_refused() { update_out "$(conf "$SU")"; }
both_fails "apt refuses a repository that serves no signed Release" 'does not have a Release file|not signed|404' unsigned_refused
mx_check "upload to the registry that signs nothing (signing none)" upload_ok "$REG_B" "$(debfile "${PLAIN}b" 2.0-1)"
b_unsigned_refused() { update_out "$(conf "$SB")"; }
both_fails "apt refuses an unsigned Release without trusted=yes" 'not signed|NO_PUBKEY|signed' b_unsigned_refused
both "with trusted=yes apt installs from the unsigned registry" \
  installs "$(conf "$SB" trusted)" "${PLAIN}b" "${PLAIN}b" "${PLAIN}b@2.0-1"
independent() { # the same package name in registry A and B is two packages
  http 200 "$(pool_url "$SB" "${PLAIN}b" 2.0-1)" && http 404 "$(pool_url "$SA" "${PLAIN}b" 2.0-1)"
}
mx_check "a package of registry B is a 404 in registry A (no fall-through)" independent

# ------------------------------------------------------- Release.gpg only
mx_check "upload to the registry that is signed with Release.gpg only" upload_ok "$REG_G" "$(debfile "$GPGP" 1.0-1)"
mx_check "the tenant signs with a detached signature only" sign "$REG_G" gpg
gpg_only_files() { http 404 "$(dist_url "$SG" stable InRelease)" && http 200 "$(dist_url "$SG" stable Release.gpg)"; }
mx_check "that registry answers 404 for InRelease and serves Release.gpg" gpg_only_files
both "apt falls back from InRelease to Release and Release.gpg and installs" \
  installs "$(conf "$SG")" "$GPGP" "$GPGP" "${GPGP}@1.0-1"
wrong_signature_refused() {
  upload_ok "$REG_G" "$(debfile "$VUP" 1.0-1)" || return 1
  sign "$REG_G" other
}
mx_check_fails "a signature by a key kurra has not registered is refused (422)" '422|key' wrong_signature_refused
mx_check "the registry keeps serving the last signed Release while a newer one waits" gpg_only_files

# ------------------------------------------------------------- Valid-Until
mx_check "upload to the registry with valid_until_days" upload_ok "$REG_V" "$(debfile "$VUP" 1.0-1)"
mx_check "the tenant signs it" sign "$REG_V"
valid_until_header() {
  local r d u
  r="$(release_text "$SV")"
  d="$(printf '%s' "$r" | awk -F': ' '/^Date:/ {print $2}')"
  u="$(printf '%s' "$r" | awk -F': ' '/^Valid-Until:/ {print $2}')"
  [ -n "$u" ] || { echo "no Valid-Until"; return 1; }
  [ "$(date -u -d "$u" +%s 2>/dev/null || date -u -j -f '%a, %d %b %Y %H:%M:%S %Z' "$u" +%s)" -gt "$(date -u -d "$d" +%s 2>/dev/null || date -u -j -f '%a, %d %b %Y %H:%M:%S %Z' "$d" +%s)" ] \
    || { echo "Valid-Until ${u} is not after Date ${d}"; return 1; }
}
mx_check "the Release carries a Valid-Until after its Date" valid_until_header
both "apt installs from a Release that is still valid" \
  installs "$(conf "$SV")" "$VUP" "$VUP" "${VUP}@1.0-1"
expired() { client "$(conf "$SV")" "sleep 3; apt-get update -o Acquire::Max-ValidTime=2 2>&1"; }
both_fails "apt refuses a Release it considers expired (the tenant must sign a renewed one)" 'expired|Valid-Until' expired

# ---------------------------------------------------------- namespace, writes
mx_check "strict mode refuses a name no reservation covers (403, names strict mode)" upload_expect 403 "$REG_A" "$(debfile "$STRICT" 1.0-1)" 'strict mode'
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  publish "$REG_A" "$STRICT" 1.0-1
}
mx_check "after reserving the name the strict-mode upload succeeds" add_strict_reservation
both "apt installs the reserved name" installs "$(conf "$SA")" "$STRICT" "$STRICT" "${STRICT}@1.0-1"
mx_check "a duplicate upload of the same package is refused (409)" upload_expect 409 "$REG_A" "$(debfile "$PLAIN" 1.1-1)"
mx_check "other bytes for an existing version are refused (409)" upload_expect 409 "$REG_A" "$WORK/debs-other/${PLAIN}_1.0-1_all.deb"
mx_check "a version older than the one the suite lists is refused (409)" upload_expect 409 "$REG_A" "$(debfile "$PLAIN" 0.9-1)"
mx_check "the original package is byte-identical after those refusals" stored_is_built
mx_check "a .udeb is refused (422, binary packages only)" upload_expect 422 "$REG_A" "$WORK/debs/${DI}_1.0-1_all.udeb" 'udeb|binary'
mx_check "a source description file is refused (422)" upload_expect 422 "$REG_A" "$WORK/debs/${NS}_1.0-1.dsc"
mx_check "a write method on a pool route is refused (405)" http 405 -X PUT -d x "$POOL1"
mirror_upload_refused() { upload_expect 409 "$REG_M" "$(debfile "$PLAIN" 1.0-1)"; }
mx_check "the admin upload route refuses a mirror (409)" mirror_upload_refused
mx_check "an upload of a ~2 MiB package is rejected with 413 (the stack sets 1 MiB)" upload_expect 413 "$REG_B" "$(debfile "$BIG" 1.0-1)"

# ------------------------------------------------- remove, restore, purge
pkgs() { echo "${T}/registries/$1/apt-packages"; } # REGISTRY
body_json() { jq -cn --arg n "$1" --arg v "$2" '{name: $n, version: $v, arch: "all", reason: "matrix"}'; } # NAME VERSION
remove() { [ "$(admin POST "$(pkgs "$1")/remove" "$(body_json "$2" "$3")")" = 200 ]; }   # REGISTRY NAME VERSION
restore() { [ "$(admin POST "$(pkgs "$1")/restore" "$(body_json "$2" "$3")")" = 200 ]; }
purge() { [ "$(admin POST "$(pkgs "$1")/purge" "$(body_json "$2" "$3")")" = 200 ]; }
POOL_RM="$(pool_url "$SA" "$RMP" 1.0-1)"
mx_check "upload the package that will be removed and sign it" publish "$REG_A" "$RMP" 1.0-1
mx_check "the same name in registry B is a separate package" upload_ok "$REG_B" "$(debfile "$RMP" 1.0-1)"
both "apt installs the package that will be removed" installs "$(conf "$SA")" "${RMP}=1.0-1" "$RMP" "${RMP}@1.0-1"
CLIENT=12
mx_check "[debian 12] apt holds the index that lists it" client "$(conf "$SA")" "apt-get update -q >/dev/null"
CLIENT=13
mx_check "[debian 13] apt holds the index that lists it" client "$(conf "$SA")" "apt-get update -q >/dev/null"
mx_check "admin removal answers 200" remove "$REG_A" "$RMP" 1.0-1
removed_file_gone() { http 404 "$POOL_RM" && http 404 -I "$POOL_RM"; }
mx_check "the removed package's file is a 404 at once, on GET and HEAD" removed_file_gone
stale_index_install() { CK_KEEP=1 client "$(conf "$SA")" "apt-get install -y -q ${RMP}=1.0-1 2>&1"; }
both_fails "an install from the index apt already holds fails on the download (404)" '404|Failed to fetch' stale_index_install
mx_check "the removed version is never uploaded again (409)" upload_expect 409 "$REG_A" "$(debfile "$RMP" 1.0-1)"
mx_check "the tenant signs the snapshot that leaves the package out" sign "$REG_A"
removed_not_listed() {
  ! authed "${BASE}/apt/${SA}/dists/stable/main/binary-amd64/Packages" | grep -q "^Package: ${RMP}\$"
}
mx_check "the new index no longer lists the removed package" removed_not_listed
fresh_pinned_fails() { client "$(conf "$SA")" "apt-get update -q >/dev/null; apt-get install -y ${RMP}=1.0-1 2>&1"; }
both_fails "a pinned install after a fresh update fails" "not found|Unable to (locate|find)" fresh_pinned_fails
mx_check "the same name in registry B is still served" http 200 "$(pool_url "$SB" "$RMP" 1.0-1)"
mx_check "another package of registry A still installs" installs "$(conf "$SA")" "$PLAIN" "$PLAIN" "${PLAIN}@1.1-1"
mx_check "admin restore answers 200" restore "$REG_A" "$RMP" 1.0-1
mx_check "the restored file is served again" http 200 "$POOL_RM"
mx_check "the tenant signs the snapshot that lists it again" sign "$REG_A"
both "after the restore a pinned install works again" installs "$(conf "$SA")" "${RMP}=1.0-1" "$RMP" "${RMP}@1.0-1"
mx_check "restoring a package that is not removed is refused (409)" test "$(admin POST "$(pkgs "$REG_A")/restore" "$(body_json "$RMP" 1.0-1)")" = 409
mx_check "removing a package that was never uploaded is a 404" test "$(admin POST "$(pkgs "$REG_A")/remove" "$(body_json "${RMP}-none" 1.0-1)")" = 404

mx_check "upload the package that will be purged and sign it" publish "$REG_A" "$RMQ" 1.0-1
POOL_RQ="$(pool_url "$SA" "$RMQ" 1.0-1)"
mx_check "purging a package that is not removed is refused (409)" test "$(admin POST "$(pkgs "$REG_A")/purge" "$(body_json "$RMQ" 1.0-1)")" = 409
mx_check "admin removal of it answers 200" remove "$REG_A" "$RMQ" 1.0-1
mx_check "admin purge answers 200" purge "$REG_A" "$RMQ" 1.0-1
mx_check "a purged package stays a 404" http 404 "$POOL_RQ"
mx_check "a purged package cannot be restored (409)" test "$(admin POST "$(pkgs "$REG_A")/restore" "$(body_json "$RMQ" 1.0-1)")" = 409
mx_check "a purged version is never uploaded again (409)" upload_expect 409 "$REG_A" "$(debfile "$RMQ" 1.0-1)"
mx_check "the purge can be repeated" purge "$REG_A" "$RMQ" 1.0-1

# ------------------------------------------------------------------- mirror
both "apt installs through the mirror with the upstream's key in signed-by" \
  installs "$(conf "$SM" upstream.asc)" "$UPN" "$UPN" "${UPN}@1.0-1"
mirror_wrong_key() { update_out "$(conf "$SM" tenant.asc)"; }
both_fails "a key that is not the upstream's refuses the mirror's Release (it is the signed upstream bytes)" 'NO_PUBKEY|not signed|signature|verif' mirror_wrong_key
mirror_urls() {
  local out
  out="$(client "$(conf "$SM" upstream.asc)" "apt-get update -q >/dev/null; apt-get install --print-uris -y ${UPN} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "'${BASE}/apt/${SM}/pool/" || { printf '%s\n' "$out"; return 1; }
}
both "the mirror's package URL is under /apt/<mirror>/pool/" mirror_urls
mirror_release_bytes() {
  [ "$(curl -sf "http://localhost:${FAKE_PORT}/dists/stable/InRelease" | sha256)" = "$(authed "$(dist_url "$SM" stable InRelease)" | sha256)" ]
}
mx_check "the mirror's InRelease is the upstream's signed bytes" mirror_release_bytes
mirror_validators() {
  local etag
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(dist_url "$SM")")"
  [ -n "$etag" ] || { echo "no ETag on the mirror's Release"; return 1; }
  http 304 -H "If-None-Match: ${etag}" "$(dist_url "$SM")" || return 1
  http 200 -I "$(dist_url "$SM")"
}
mx_check "the mirror's Release answers HEAD and a conditional request" mirror_validators
mirror_second_update() { # apt sends If-Modified-Since only, so the signed Release comes again; the indexes it names are not fetched
  local out
  client "$(conf "$SM" upstream.asc)" "apt-get update -q >/dev/null"
  out="$(CK_KEEP=1 client "$(conf "$SM" upstream.asc)" "apt-get update $DEBUG 2>&1")" || { printf '%s\n' "$out"; return 1; }
  ! printf '%s' "$out" | grep -Eq 'GET /apt/[^ ]*/(by-hash|main)/' || { echo "apt fetched an index it already had:"; printf '%s\n' "$out" | grep GET; return 1; }
}
both "a second update through the mirror fetches the Release again but none of the indexes it already has" mirror_second_update
mx_check "HEAD on a mirrored package is 405" http 405 -I "${BASE}/apt/${SM}/pool/main/m/${UPN}/${UPN}_1.0-1_all.deb"
MIRROR_BYHASH="$(authed "$(dist_url "$SM")" | awk '/^SHA256:/ {s=1; next} /^[A-Za-z]/ {s=0} s && /main\/binary-amd64\/Packages.xz/ {print $1}')"
by_hash_cached() {
  local url="${BASE}/apt/${SM}/dists/stable/main/binary-amd64/by-hash/SHA256/${MIRROR_BYHASH}"
  authed "$url" -o /dev/null && authed "$url" -o /dev/null || return 1
  [ "$(fake_requests | grep -c "by-hash/SHA256/${MIRROR_BYHASH} ")" = 1 ] || { echo "the upstream saw the by-hash file more than once"; fake_requests | grep by-hash; return 1; }
}
mx_check "a by-hash index file is cached after its hash was checked: the upstream was asked once" by_hash_cached
mirror_pdiff() { http 404 "${BASE}/apt/${SM}/dists/stable/main/binary-amd64/Packages.diff/Index"; }
mx_check "the mirror relays the upstream's 404 for a pdiff index" mirror_pdiff
mx_check "apt installs through the mirror with an upstream credential (own-host package)" \
  installs "$(conf "$SC" upstream.asc)" "$UPC" "$UPC" "${UPC}@1.0-1"
mx_check "apt installs a package the upstream redirects to a second host" \
  installs "$(conf "$SC" upstream.asc)" "$UPF" "$UPF" "${UPF}@1.0-1"
credential_seen() {
  local reqs
  reqs="$(fake_requests)"
  printf '%s\n' "$reqs" | grep -q "^GET /pool/main/m/${UPC}/${UPC}_1.0-1_all.deb auth=yes" || { echo "the package request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /dists/stable/InRelease auth=yes" || { echo "no InRelease request carried Authorization"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the upstream's Release and own packages" credential_seen
no_auth_for_plain_mirror() { ! fake_requests | grep -E "^GET /pool/main/m/${UPN}/" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent no Authorization for its package" no_auth_for_plain_mirror
second_host_clean() {
  far_requests | grep -q "^GET /pool/main/f/${UPF}/" || { echo "the second host was never asked for the package"; far_requests; return 1; }
  ! far_requests | grep -q 'auth=yes' || { echo "the second host received Authorization:"; far_requests; return 1; }
}
mx_check "the package on a second host was fetched without Authorization" second_host_clean
only_the_credential() {
  local seen
  seen="$(curl -sf "http://localhost:${FAKE_PORT}/__auths" | jq -r '.[]')"
  [ "$seen" = "$UPSTREAM_CRED_AUTH" ] || { echo "upstream saw: ${seen}"; return 1; }
}
mx_check "the only Authorization value the upstream saw is the mirror's credential, never the client's token" only_the_credential

# ------------------------------------------------------------ flat mirror
flat_install() {
  installs "$(conf "$SF" upstream.asc "$FLAT" "")" "$UPL" "$UPL" "${UPL}@1.0-1"
}
CLIENT=12
mx_check "[debian 12] apt installs from a flat repository through the mirror" flat_install
CLIENT=13
mx_check "[debian 13] apt installs from a flat repository through the mirror" flat_install
flat_clean() {
  fake_requests | grep -q '^GET /flat/InRelease ' || { echo "the upstream never saw /flat/InRelease"; fake_requests | grep flat; return 1; }
  ! fake_requests | grep -q '/\./' || { echo "a ./ reached the upstream"; fake_requests | grep '/\./'; return 1; }
  fake_requests | grep -q "^GET /flat/${UPL}_1.0-1_all.deb " || { echo "the flat package was not fetched from /flat/"; return 1; }
}
mx_check "the flat upstream was asked for InRelease and the package without the ./ " flat_clean

# ------------------------------------------------------- ever-hosted deny
SHADOW_DEB="${BASE}/apt/${SM}/pool/main/m/${SHADOW}/${SHADOW}_9.0-1_all.deb"
mx_check "the mirror serves the public package and caches it" authed -o /dev/null "$SHADOW_DEB"
mx_check "uploading that public name to hosted registry B is refused until an override is recorded (409)" \
  upload_expect 409 "$REG_B" "$(debfile "$SHADOW" 1.0-1)" 'already|override|cache holds|lists'
record_override() {
  local got
  got="$(admin PUT "${T}/shadow-overrides" "{\"ecosystem\":\"apt\",\"name\":\"${SHADOW}\"}")"
  [ "$got" = 200 ] || { echo "override answered '${got}'"; return 1; }
}
mx_check "a registries:admin override for the name is recorded" record_override
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=apt&name=${SHADOW}'"
mx_check "the upload to hosted registry B now succeeds" upload_ok "$REG_B" "$(debfile "$SHADOW" 1.0-1)"
mx_check "the cached public package is now a 403 on the mirror" http 403 "$SHADOW_DEB"
both_conf() { printf '%s\n%s\n' "$(conf "$SB" trusted)" "$(conf "$SM" upstream.asc)"; }
shadow_unpinned() { client "$(both_conf)" "apt-get update -q >/dev/null; apt-get install -y ${SHADOW} 2>&1"; }
both_fails "an unpinned install of that name picks the mirror's higher version and stops on the 403" '403' shadow_unpinned
shadow_pinned() {
  client "$(both_conf)" "printf 'Package: ${SHADOW}\nPin: release o=${SB}\nPin-Priority: 1001\n' >/etc/apt/preferences.d/hosted
apt-get update -q >/dev/null
apt-get install -y -q ${SHADOW} >/dev/null 2>&1
cat $(marker "$SHADOW")" | tail -n 1
}
both "pinning the name to the hosted registry installs the hosted package and never asks the mirror" \
  expect_output "^${SHADOW}@1.0-1\$" shadow_pinned
shadow_denied() {
  local slug
  for slug in "$SM" "$SC"; do
    http 403 "${BASE}/apt/${slug}/pool/main/m/${SHADOW}/${SHADOW}_9.0-1_all.deb" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry uploaded" shadow_denied
listed_on_mirror() { authed "${BASE}/apt/${SM}/dists/stable/main/binary-amd64/by-hash/SHA256/$(mirror_packages_hash)" | grep -q "^Package: ${SHADOW}\$"; }
mirror_packages_hash() { authed "$(dist_url "$SM")" | awk '/^SHA256:/ {s=1; next} /^[A-Za-z]/ {s=0} s && /main\/binary-amd64\/Packages$/ {print $1}'; }
mx_check "the mirror still lists the name in its untouched Packages index" listed_on_mirror
mirror_other_ok() { installs "$(conf "$SM" upstream.asc)" "$UPN" "$UPN" "${UPN}@1.0-1"; }
both "another package of the mirror is still served" mirror_other_ok

# ============================================================ blocked versions
# A manual block on one version of a hosted package leaves it out of the index
# (registry B signs nothing, so the next read rebuilds it) and refuses its file
# with 451. A mirror's index is the upstream's signed bytes and still lists the
# version; only its download is refused.
mx_on_exit "mx_unblock apt true '${BLK}' 2.0-1"
mx_on_exit "mx_unblock apt false '${UPN}' 1.0-1"
expect_value() { # WANT CMD...: CMD prints WANT
  local want="$1" got
  shift
  got="$("$@")"
  [ "$got" = "$want" ] || { echo "got '${got}', expected '${want}'"; return 1; }
}
refused_451() { # URL: 451, and the body carries the block's reason
  local body
  http 451 "$1" || return 1
  body="$(mx_curl -H "Authorization: ${MX_BASIC}" "$1")"
  [[ "$body" == *"$MX_BLOCK_REASON"* ]] || { echo "451 body without the reason: ${body}"; return 1; }
}
listed_versions() { # CONF NAME: the versions apt-cache lists for NAME after an update
  local out
  out="$(client "$1" "apt-get update -q 2>&1; echo; apt-cache madison $2 | awk '{print \$3}' | sort | tr '\n' ' '")" || { printf '%s\n' "$out" >&2; return 1; }
  [ -n "$(printf '%s' "$out" | tail -n 1)" ] || printf '%s\n' "$out" >&2
  printf '%s' "$out" | tail -n 1
}
BLK_CONF="$(conf "$SB" trusted)"
MIRROR_CONF="$(conf "$SM" upstream.asc)"
mx_check "upload the first version of the package to be blocked (1.0-1)" upload_ok "$REG_B" "$(debfile "$BLK" 1.0-1)"
mx_check "upload the second version (2.0-1)" upload_ok "$REG_B" "$(debfile "$BLK" 2.0-1)"
both "before the block apt installs the newest version" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@2.0-1"
mx_check "blocking 2.0-1 answers 201" expect_value 201 mx_block apt true "$BLK" 2.0-1
mx_check "the blocked version's file is refused (451) with the reason" refused_451 "$(pool_url "$SB" "$BLK" 2.0-1)"
# The suite lists one version per package; with the newest blocked it lists
# the version that one superseded instead.
blocked_not_listed() { expect_value "1.0-1 " listed_versions "$BLK_CONF" "$BLK"; }
both "the rebuilt index lists 1.0-1 in place of the blocked 2.0-1" blocked_not_listed
both "with 2.0-1 blocked the plain install gets 1.0-1" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@1.0-1"
blocked_pinned() { installs "$BLK_CONF" "${BLK}=2.0-1" "$BLK" "${BLK}@2.0-1"; }
both_fails "installing the blocked version by number fails as not available" 'Version .* not found|not available|Unable to locate' blocked_pinned
mx_check "unblocking answers 204" expect_value 204 mx_unblock apt true "$BLK" 2.0-1
both "after the unblock the index lists 2.0-1 again and the plain install gets it" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@2.0-1"
mx_check "the unblocked file is served again" http 200 "$(pool_url "$SB" "$BLK" 2.0-1)"

MIRROR_BLK_URL="${BASE}/apt/${SM}/pool/main/m/${UPN}/${UPN}_1.0-1_all.deb"
mx_check "blocking the mirror's package answers 201" expect_value 201 mx_block apt false "$UPN" 1.0-1
mx_check "the mirror's file is refused (451) with the reason" refused_451 "$MIRROR_BLK_URL"
mirror_still_listed() { expect_value "1.0-1 " listed_versions "$MIRROR_CONF" "$UPN"; }
both "the mirror's signed index still lists the blocked version" mirror_still_listed
mirror_blocked_install() { installs "$MIRROR_CONF" "${UPN}=1.0-1" "$UPN" "${UPN}@1.0-1"; }
both_fails "apt installing the blocked mirrored version fails at the download (451)" '451|legal reasons' mirror_blocked_install
mx_check "unblocking the mirror's package answers 204" expect_value 204 mx_unblock apt false "$UPN" 1.0-1
both "after the unblock apt installs through the mirror again" installs "$MIRROR_CONF" "$UPN" "$UPN" "${UPN}@1.0-1"

# ================================================================ delivery mode
# Hosted registry A (PLAIN 1.1-1, the version its signed index lists now) and
# the mirror (UPN 1.0-1, cached above), with apt 2.6 and apt 3.0. The package
# is fetched into an empty archive cache with no installed copy. The tenant's
# hosted registries uploaded packages, so the mirror has a deny list and reads
# every .deb's control file: it streams them in redirect mode too, as its
# delivery capability says.
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="$(pool_url "$SA" "$PLAIN" 1.1-1)"
DLV_MIRROR_URL="${BASE}/apt/${SM}/pool/main/m/${UPN}/${UPN}_1.0-1_all.deb"
DLV_HOSTED_SHA="$(sha256 <"$(debfile "$PLAIN" 1.1-1)")"
DLV_UPSTREAM_SHA="$(sha256 <"${WORK}/up/pool/main/m/${UPN}/${UPN}_1.0-1_all.deb")"
dl_known() { [ -n "$DLV_HOSTED_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ]; }
mx_check "delivery: the reference hashes are known" dl_known

# dl_apt CONF PACKAGE MARKER EXPECTED: apt-get install of PACKAGE after
# apt-get clean, so the .deb really downloads.
dl_apt() {
  local got
  got="$(client "$1" "apt-get update -q >/dev/null; apt-get clean; apt-get install -y -q --no-install-recommends $2 >/dev/null; cat $(marker "$3")" 2>&1)" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$(printf '%s' "$got" | tail -n 1)" = "$4" ] || { echo "got '${got}', expected '${4}'"; return 1; }
}
for v in 12 13; do
  CLIENT=$v
  mx_check "[debian ${v}] delivery proxy: apt installs a hosted package, storage untouched" mx_dlv_proxy "$REG_A" dl_apt "$(conf "$SA")" "${PLAIN}=1.1-1" "$PLAIN" "${PLAIN}@1.1-1"
  mx_check "[debian ${v}] delivery proxy: apt installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_apt "$(conf "$SM" upstream.asc)" "$UPN" "$UPN" "${UPN}@1.0-1"
done
mx_check "delivery redirect: the hosted .deb answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
dl_mirror_streams() {
  mx_delivery "$REG_M" redirect || return 1
  mx_expect_streamed -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
}
mx_check "delivery redirect: the mirror's .deb streams (200) because the mirror has a deny list" dl_mirror_streams
dl_streams() {
  http 200 "$(dist_url "$SA")" && http 200 "$(dist_url "$SA" stable InRelease)" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: Release and InRelease stream (200) and an unauthenticated .deb GET is 401" dl_streams
mx_check "delivery redirect: the hosted .deb's bytes through the redirect are what dpkg-deb made" mx_dlv_bytes "$DLV_HOSTED_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's .deb bytes are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
# dl_mirror_redirect_streams: in redirect mode apt installs through the
# mirror and storage is never contacted (the deny list makes it stream).
dl_mirror_redirect_streams() {
  mx_delivery "$REG_M" redirect || return 1
  mx_storage_reset
  dl_apt "$(conf "$SM" upstream.asc)" "$UPN" "$UPN" "${UPN}@1.0-1" || return 1
  mx_storage_untouched
}
for v in 12 13; do
  CLIENT=$v
  mx_check "[debian ${v}] delivery redirect: apt installs a hosted package from storage (hash checked against the signed index, no Authorization)" \
    mx_dlv_redirect "$REG_A" dl_apt "$(conf "$SA")" "${PLAIN}=1.1-1" "$PLAIN" "${PLAIN}@1.1-1"
  mx_check "[debian ${v}] delivery redirect: apt installs through the mirror with a deny list, streamed, storage untouched" \
    dl_mirror_redirect_streams
  mx_check "[debian ${v}] delivery redirect: apt refuses a redirect from https kurra to http storage" \
    mx_dlv_downgrade 'Redirection from https to .* is forbidden' "$REG_A" dl_apt "$(conf "$SA")" "${PLAIN}=1.1-1" "$PLAIN" "${PLAIN}@1.1-1"
done

mx_finish
