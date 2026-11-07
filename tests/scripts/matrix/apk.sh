#!/usr/bin/env bash
# apk repositories against hosted and mirror registries, with the real apk of
# Alpine 3.20 (apk-tools 2) and of the newest Alpine (apk-tools 3, which still
# reads this format) in containers. Each run creates three hosted registries
# (one with tenant signing) and two mirrors (one with an upstream credential)
# of a throwaway signed Alpine repository: nothing reaches a public mirror.
# Packages are built with abuild-tar in a tools container, which also holds
# the signing keys; kurra only ever sees the public keys. The two clients live
# in containers for the whole run, so a check can look at the cache apk kept.
#   hosted, signed: the tenant fetches the pending APKINDEX, signs it with
#     openssl outside kurra and uploads the signature; apk installs with the
#     tenant's key in /etc/apk/keys and no --allow-untrusted, upgrades after
#     the next signature, resolves a dependency between hosted packages, and
#     refuses a key it was given under the tenant's key name that is another
#     one, no key at all, and a registry that was never signed
#   hosted, unsigned: apk refuses the index without --allow-untrusted and
#     installs with it
#   writes: duplicates and other bytes are 409 with the original unchanged, an
#     unsigned package, one signed by an unknown key and a file that is not an
#     apk are 422, strict mode refuses an unreserved name until it is
#     reserved, a mirror refuses an upload and an upload of 2 MiB is 413
#   removal: an administrator removes a package, its file is a 404 at once
#     (GET and HEAD), an install from the index apk already holds fails on the
#     download, a fresh index no longer lists it once the tenant signs the
#     snapshot, the same version cannot be uploaded again, restore brings it
#     back, purge deletes the file for good
#   mirrors: apk installs through a mirror with the upstream's key (and
#     refuses another), the index is the upstream's signed bytes, a package is
#     fetched from the upstream once and then served from the cache, HEAD on a
#     package is 405, Authorization goes to the upstream only when a credential
#     is configured (never the client's token), and a name a hosted registry
#     uploaded is a 403 on download
# A removed package can never be uploaded again, so each run leaves uniquely
# named packages on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

A320_IMG="alpine:3.20"
A3_IMG="alpine:3"
TOOLS_IMG="kurra-matrix-apktools:dev"
PY_IMG="python:3-alpine"
mx_pull "$A320_IMG"
mx_pull "$A3_IMG"
mx_pull "$PY_IMG"
docker build -q -t "$TOOLS_IMG" -f tests/scripts/matrix/files/apk-tools.Dockerfile tests/scripts/matrix/files >/dev/null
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
SA="mx-apk-a-${RUNID}" # hosted, tenant signing, strict mode
SB="mx-apk-b-${RUNID}" # hosted, unsigned
SU="mx-apk-u-${RUNID}" # hosted, tenant signing, never signed
SM="mx-apk-m-${RUNID}" # mirror
SC="mx-apk-c-${RUNID}" # mirror with an upstream credential
NS="mxapk${RUNID}"
PLAIN="${NS}-plain"
LIB="${NS}-lib"
APP="${NS}-app"
STRICT="mxz${RUNID}-strict"
UNS="${NS}-uns"
BADSIG="${NS}-bad"
BIG="${NS}-big"
RMP="${NS}-rem" # removed, restored
RMQ="${NS}-prg" # removed, purged
BLK="${NS}-blk" # two versions, the newer blocked
SHADOW="mxshadow${RUNID}-pub"
UPN="mxup${RUNID}-n"
UPC="mxup${RUNID}-c"
UPR="mxup${RUNID}-r" # signed by the upstream key, for the revoke checks
SR="mx-apk-r-${RUNID}" # mirror holding the upstream key
BASE="${MX_BASE}"
BRANCH="v3.20"
TENANT_KEY="tenant-${RUNID}.rsa.pub"
UPSTREAM_KEY="upstream-${RUNID}.rsa.pub"
UPSTREAM_CRED_AUTH="Basic $(printf 'matrix:matrix-upstream-secret' | base64 | tr -d '\n')"

# Build the packages, the signed upstream and the keys in one tools container.
mkdir -p "$WORK/apks" "$WORK/up" "$WORK/pub" "$WORK/keys"
prep() {
  docker run --rm --name "kurra-matrix-apkprep-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    -v "${WORK}:/work" -v "${FILES}:/files:ro" "$TOOLS_IMG" sh -c "
set -e
. /files/apk-build.sh
for k in tenant other upstream; do
  apk_keygen /work/keys \$k-${RUNID}
  cp /work/keys/\$k-${RUNID}.rsa.pub /work/pub/
done
D=/work/apks
export APK_SIGN=/work/keys/tenant-${RUNID}
apk_build \$D ${PLAIN} 1.0-r0
apk_build \$D ${PLAIN} 1.1-r0
APK_TAG=-other apk_build /work/apks-other ${PLAIN} 1.0-r0
apk_build \$D ${LIB} 1.0-r0
apk_build \$D ${APP} 1.0-r0 ${LIB}
APK_TAG=-hosted apk_build \$D ${SHADOW} 1.0-r0
apk_build \$D ${STRICT} 1.0-r0
apk_build \$D ${RMP} 1.0-r0
apk_build \$D ${RMQ} 1.0-r0
APK_SIGN=/work/keys/other-${RUNID} apk_build \$D ${BADSIG} 1.0-r0
unset APK_SIGN
apk_build \$D ${UNS} 1.0-r0
apk_build \$D ${BLK} 1.0-r0
apk_build \$D ${BLK} 2.0-r0
APK_BIGBYTES=2097152 apk_build \$D ${BIG} 1.0-r0
printf 'not an apk' >\$D/${NS}-junk-1.0-r0.apk

# The upstream: one signed index per architecture directory.
for a in x86_64 aarch64; do
  U=/work/up/${BRANCH}/main/\$a
  APK_ARCH=\$a apk_build \$U ${UPN} 1.0-r0
  APK_ARCH=\$a apk_build \$U ${UPC} 1.0-r0
  APK_SIGN=/work/keys/upstream-${RUNID} APK_ARCH=\$a apk_build \$U ${UPR} 1.0-r0
  APK_ARCH=\$a APK_TAG=-upstream apk_build \$U ${SHADOW} 9.0-r0
  apk_index \$U /work/keys upstream-${RUNID}
done
chown -R $(id -u):$(id -g) /work
"
}
prep || fail_setup "could not build the packages and the upstream"
[ -s "$WORK/pub/${TENANT_KEY}" ] || fail_setup "no signing key"
chmod -R u+rwX "$WORK"

# The fake upstream: a static directory that records every request.
FAKE_CT="kurra-matrix-fakeapk-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 \
  -v "${FILES}/fake-apt-repo.py:/fake.py:ro" -v "${WORK}/up:/up:ro" "$PY_IMG" python /fake.py 8080 /up >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake alpine repository did not start"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests" | jq -r '.[]'; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-apk-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
ARCHS='"architectures":["x86_64","aarch64"]'
REG_A="$(create_registry "{\"ecosystem\":\"apk\",\"kind\":\"hosted\",\"slug\":\"${SA}\",\"settings\":{\"signing\":\"tenant\",${ARCHS}}}")"
REG_B="$(create_registry "{\"ecosystem\":\"apk\",\"kind\":\"hosted\",\"slug\":\"${SB}\",\"settings\":{${ARCHS}}}")"
REG_U="$(create_registry "{\"ecosystem\":\"apk\",\"kind\":\"hosted\",\"slug\":\"${SU}\",\"settings\":{\"signing\":\"tenant\",${ARCHS}}}")"
REG_M="$(create_registry "{\"ecosystem\":\"apk\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"apk\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "${NS}-*")" = 201 ] || fail_setup "reserve ${NS}-*"
# Only A runs in strict mode; the others upload names A also uses.
for r in "$REG_B" "$REG_U"; do
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${r}")" = 200 ] \
    || fail_setup "turn strict mode off on ${r}"
done
register_key() { # REGISTRY
  [ "$(jq -Rs --arg l "$TENANT_KEY" '{key_type: "rsa", public_key: ., label: $l}' <"$WORK/pub/${TENANT_KEY}" |
    mx_api -o /dev/null -w '%{http_code}' -X POST -d @- "${T}/registries/$1/signing-keys")" = 201 ] \
    || fail_setup "register the signing key on $1"
}
register_key "$REG_A"
register_key "$REG_U" # registry U's index is never signed: it stays pending and serves nothing

# ----------------------------------------------------------------- helpers
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
authed() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$@"; }
http() { mx_status "$1" -H "Authorization: ${MX_BASIC}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
apkfile() { echo "$WORK/apks/$1-$2.apk"; } # NAME VERSION
repo_url() { echo "${BASE}/apk/$1/${BRANCH}/main"; } # SLUG
pkg_url() { echo "$(repo_url "$1")/x86_64/$2-$3.apk"; } # SLUG NAME VERSION

upload() { # REGISTRY FILE -> HTTP status; the body lands in $WORK/last.json
  mx_api_form -o "$WORK/last.json" -w '%{http_code}' -F "branch=${BRANCH}" -F "apk=@$2" "${T}/registries/$1/apk-packages"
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
# sign REGISTRY [tenant|other]: sign the pending APKINDEX of each architecture
# with the tenant's key (or the key kurra does not know) using openssl, and
# upload the signatures.
sign() {
  local reg="$1" key="${2:-tenant}" arch rev out
  for arch in x86_64 aarch64; do
    local base="${T}/registries/${reg}/apk/repositories/${BRANCH}/main/${arch}/pending-index"
    mx_api_form -o "$WORK/pending.idx" -D "$WORK/pending.hdr" "$base" >/dev/null
    [ "$(wc -c <"$WORK/pending.idx")" -gt 20 ] || { echo "no pending index for ${arch}"; cat "$WORK/pending.idx"; return 1; }
    rev="$(awk 'BEGIN{IGNORECASE=1} /^x-kurra-snapshot-revision:/ {gsub(/\r/,""); print $2}' "$WORK/pending.hdr")"
    docker run --rm --label "kurra-matrix=${MX_RUN}" -v "${WORK}:/work" "$TOOLS_IMG" sh -c "
set -e
cd /work
openssl dgst -sha256 -sign keys/${key}-${RUNID}.rsa -out pending.sig pending.idx
chown $(id -u):$(id -g) pending.sig"
    out="$(mx_api_form -o "$WORK/signed.json" -w '%{http_code}' -X PUT -H 'Content-Type: application/octet-stream' \
      --data-binary "@$WORK/pending.sig" "${base}/signature?key_name=${TENANT_KEY}&hash=sha256&revision=${rev}")"
    [ "$out" = 200 ] || { echo "signature for ${arch} answered ${out}: $(cat "$WORK/signed.json")"; return 1; }
  done
}
# publish REGISTRY NAME VERSION [nosign]: upload, and sign unless told not to.
publish() {
  upload_ok "$1" "$(apkfile "$2" "$3")" || return 1
  [ "${4:-sign}" = nosign ] || sign "$1"
}

# The clients: one long-lived container per Alpine image. client CONF SCRIPT
# runs SCRIPT after configuring apk with CONF (see apk-client-boot.sh).
start_client() { # NAME IMAGE
  docker run -d --name "kurra-matrix-apk$1-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    --network "container:${MX_NS}" \
    -v "${MX_ROOT}/deploy/dev-tls/cert.pem:/kurra-cert.pem:ro" \
    -v "${WORK}/pub:/work:ro" -v "${FILES}:/files:ro" "$2" sleep 7200 >/dev/null
}
start_client 320 "$A320_IMG"
start_client 3 "$A3_IMG"
CLIENT=320 # which container client() runs in
client() { # CONF SCRIPT
  docker exec -e "CONF=$1" -e "BASE=${BASE}" -e "TOKEN=${MX_TOKEN}" -e "CK_KEEP=${CK_KEEP:-}" \
    "kurra-matrix-apk${CLIENT}-${MX_RUN}" sh -c ". /files/apk-client-boot.sh; set -e; $2"
}
conf() { printf '%s|%s|%s|%s\n' "$1" "${2:-${TENANT_KEY}}" "${3:-${TENANT_KEY}}" "${4:-${BRANCH}}"; } # SLUG [KEYFILE [KEYNAME [BRANCH]]]
NOKEY() { printf '%s|none||%s\n' "$1" "${BRANCH}"; }

both() { # DESCRIPTION CHECKFN ARGS...: run a check against both clients
  local d="$1" fn="$2" v
  shift 2
  for v in 320 3; do
    CLIENT=$v
    mx_check "[alpine ${v}] ${d}" "$fn" "$@"
  done
}
both_fails() { # DESCRIPTION REGEX CHECKFN ARGS...
  local d="$1" re="$2" fn="$3" v
  shift 3
  for v in 320 3; do
    CLIENT=$v
    mx_check_fails "[alpine ${v}] ${d}" "$re" "$fn" "$@"
  done
}

marker() { echo "/usr/share/kurra-matrix/$1"; }
# installs CONF SPEC NAME WANT [APK_FLAGS]: update, add SPEC and read its marker file.
installs() {
  local got
  got="$(client "$1" "apk update ${5:-} >/dev/null; apk add ${5:-} $2 >/dev/null; cat $(marker "$3")" 2>&1)" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$(printf '%s' "$got" | tail -n 1)" = "$4" ] || { echo "got '${got}', expected '${4}'"; return 1; }
}
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
update_out() { client "$1" "apk update 2>&1"; } # CONF
# refused CONF NAME: update and add NAME, which fails when apk does not trust the index.
refused() { client "$1" "apk update 2>&1; apk add $2 2>&1"; }
# index_text SLUG ARCH: the text of the served APKINDEX (the signature segment
# and the content segment are one gzip stream of one tar).
index_text() { authed "$(repo_url "$1")/$2/APKINDEX.tar.gz" | gzip -dc | tar -xOf - APKINDEX; }

# --------------------------------------------------------------- versions
CLIENT=320
mx_check "apk of alpine 3.20 is apk-tools 2" expect_output '^apk-tools 2\.' client "$(NOKEY "$SA")" "apk --version"
CLIENT=3
mx_check "apk of the newest alpine is apk-tools 3" expect_output '^apk-tools 3\.' client "$(NOKEY "$SA")" "apk --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg u "$SU" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "apk") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$u] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "three hosted registries and two mirrors exist through the admin API" registries_listed
wrong_token() { MX_TOKEN=not-a-token update_out "$(conf "$SA")"; }
both_fails "apk with a wrong token is rejected" '401|unauthorized|temporary error|UNAVAILABLE' wrong_token
mx_check "a repository file without credentials is a 401 with a Basic challenge" \
  expect_output 'WWW-Authenticate: Basic' mx_curl -s -D - -o /dev/null "$(repo_url "$SA")/x86_64/APKINDEX.tar.gz"

# --------------------------------------------- hosted registry A: signing
mx_check "upload the first version (1.0-r0)" upload_ok "$REG_A" "$(apkfile "$PLAIN" 1.0-r0)"
nothing_before_signing() { http 404 "$(repo_url "$SA")/x86_64/APKINDEX.tar.gz" && http 404 "$(pkg_url "$SA" "$PLAIN" 1.0-r0)"; }
mx_check "a registry with tenant signing serves no index and no package until the tenant signs (404)" nothing_before_signing
mx_check "the tenant signs the pending index of each architecture with openssl and kurra accepts it" sign "$REG_A"
update_ok() { expect_output 'OK:' update_out "$1"; }
both "apk update verifies the tenant-signed index with the key in /etc/apk/keys" update_ok "$(conf "$SA")"
both "apk installs the package without --allow-untrusted" installs "$(conf "$SA")" "${PLAIN}=1.0-r0" "$PLAIN" "${PLAIN}@1.0-r0"
wrong_key() { refused "$(conf "$SA" "other-${RUNID}.rsa.pub" "$TENANT_KEY")" "$PLAIN"; }
both_fails "another key under the tenant's key name is refused (BAD signature)" 'BAD signature|UNTRUSTED' wrong_key
no_key() { refused "$(NOKEY "$SA")" "$PLAIN"; }
both_fails "no key at all is refused (UNTRUSTED)" 'UNTRUSTED|BAD signature' no_key
urls_have_prefix() {
  local out
  out="$(client "$(conf "$SA")" "apk update >/dev/null; apk fetch --url ${PLAIN} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "/apk/${SA}/${BRANCH}/main/" || { echo "no URL under /apk/${SA}/:"; printf '%s\n' "$out"; return 1; }
}
both "the package URL apk uses is under /apk/<slug>/<branch>/<repo>/" urls_have_prefix
keys_served() { authed "${BASE}/apk/${SA}/keys.pem" | grep -q 'BEGIN PUBLIC KEY' && authed "${BASE}/apk/${SA}/keys/${TENANT_KEY}" | grep -q 'BEGIN PUBLIC KEY'; }
mx_check "keys.pem and keys/<name> serve the registered public key" keys_served

# --------------------------------------------------- validators and ranges
POOL1="$(pkg_url "$SA" "$PLAIN" 1.0-r0)"
stored_is_built() { [ "$(authed "$POOL1" | sha256)" = "$(sha256 <"$(apkfile "$PLAIN" 1.0-r0)")" ]; }
mx_check "the registry serves the exact bytes that were uploaded" stored_is_built
pool_validators() {
  local etag size
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$POOL1")"
  size="$(mx_header content-length -I -H "Authorization: ${MX_BASIC}" "$POOL1")"
  [ -n "$etag" ] || { echo "no ETag"; return 1; }
  [ "$size" = "$(wc -c <"$(apkfile "$PLAIN" 1.0-r0)" | tr -d ' ')" ] || { echo "HEAD Content-Length ${size}"; return 1; }
  http 200 -I "$POOL1" || return 1
  http 304 -H "If-None-Match: ${etag}" "$POOL1"
}
mx_check "a package answers HEAD with its length, has an ETag and answers 304 to If-None-Match" pool_validators
range_ok() {
  [ "$(mx_curl -o /dev/null -w '%{http_code}' -H "Authorization: ${MX_BASIC}" -r 10-99 "$POOL1")" = 206 ] || return 1
  [ "$(authed -r 10-99 "$POOL1" | sha256)" = "$(tail -c +11 "$(apkfile "$PLAIN" 1.0-r0)" | head -c 90 | sha256)" ]
}
mx_check "a Range request on a package answers 206 with exactly those bytes" range_ok
index_validators() {
  local etag
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(repo_url "$SA")/x86_64/APKINDEX.tar.gz")"
  [ -n "$etag" ] || { echo "no ETag"; return 1; }
  http 304 -H "If-None-Match: ${etag}" "$(repo_url "$SA")/x86_64/APKINDEX.tar.gz" || return 1
  http 200 -I "$(repo_url "$SA")/x86_64/APKINDEX.tar.gz"
}
mx_check "the index has an ETag, answers 304 to If-None-Match and HEAD" index_validators

# ------------------------------------------------------------- upgrade
for v in 320 3; do CLIENT=$v; mx_check "[alpine ${v}] install 1.0-r0 and keep the index that lists it" installs "$(conf "$SA")" "$PLAIN" "$PLAIN" "${PLAIN}@1.0-r0"; done
mx_check "upload the second version (1.1-r0), unsigned until the tenant signs" upload_ok "$REG_A" "$(apkfile "$PLAIN" 1.1-r0)"
pending_not_served() { CK_KEEP=1 client "$(conf "$SA")" "apk update >/dev/null; apk version ${PLAIN} | grep -q ' = '"; }
both "while the new index waits for a signature, clients still see the signed one" pending_not_served
mx_check "the tenant signs the new index" sign "$REG_A"
upgrades() {
  local out
  out="$(CK_KEEP=1 client "$(conf "$SA")" "apk update >/dev/null; apk upgrade 2>&1; cat $(marker "$PLAIN")")" || { printf '%s\n' "$out"; return 1; }
  [ "$(printf '%s' "$out" | tail -n 1)" = "${PLAIN}@1.1-r0" ] || { printf '%s\n' "$out" | tail -n 8; return 1; }
}
both "apk update and apk upgrade move 1.0-r0 to 1.1-r0" upgrades
mx_check "the superseded 1.0-r0 is still served (a supersede is not a removal)" http 200 "$POOL1"
dependency() {
  local out
  out="$(client "$(conf "$SA")" "apk update >/dev/null; apk add ${APP} >/dev/null 2>&1; cat $(marker "$APP") $(marker "$LIB")")" || { printf '%s\n' "$out"; return 1; }
  [ "$out" = "$(printf '%s@1.0-r0\n%s@1.0-r0' "$APP" "$LIB")" ] || { echo "got '${out}'"; return 1; }
}
mx_check "upload the library" publish "$REG_A" "$LIB" 1.0-r0 nosign
mx_check "upload the package that depends on it and sign" publish "$REG_A" "$APP" 1.0-r0
both "apk resolves a depends between hosted packages" dependency
every_arch() { # an architecture-independent package is in the index of each architecture
  local a
  for a in x86_64 aarch64; do
    index_text "$SA" "$a" | grep -q "^P:${PLAIN}\$" || { echo "${PLAIN} missing from ${a}"; return 1; }
  done
}
mx_check "a noarch package is listed in the index of each declared architecture" every_arch

# ------------------------------------------------------- unsigned registries
mx_check "upload to the registry that is never signed" upload_ok "$REG_U" "$(apkfile "$LIB" 1.0-r0)"
unsigned_pending() { http 404 "$(repo_url "$SU")/x86_64/APKINDEX.tar.gz"; }
mx_check "a registry whose index was never signed serves no index (404)" unsigned_pending
mx_check "upload to the registry that signs nothing (signing none)" upload_ok "$REG_B" "$(apkfile "$UNS" 1.0-r0)"
b_unsigned_refused() { refused "$(NOKEY "$SB")" "$UNS"; }
both_fails "apk refuses an unsigned index without --allow-untrusted" 'UNTRUSTED' b_unsigned_refused
both "with --allow-untrusted apk installs from the unsigned registry" \
  installs "$(NOKEY "$SB")" "$UNS" "$UNS" "${UNS}@1.0-r0" --allow-untrusted
independent() { # the same package name in registry A and B is two packages
  http 200 "$(pkg_url "$SB" "$UNS" 1.0-r0)" && http 404 "$(pkg_url "$SA" "$UNS" 1.0-r0)"
}
mx_check "a package of registry B is a 404 in registry A (no fall-through)" independent

# ---------------------------------------------------------- namespace, writes
mx_check "strict mode refuses a name no reservation covers (403, names strict mode)" upload_expect 403 "$REG_A" "$(apkfile "$STRICT" 1.0-r0)" 'strict mode'
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  publish "$REG_A" "$STRICT" 1.0-r0
}
mx_check "after reserving the name the strict-mode upload succeeds" add_strict_reservation
both "apk installs the reserved name" installs "$(conf "$SA")" "$STRICT" "$STRICT" "${STRICT}@1.0-r0"
mx_check "a duplicate upload of the same package is refused (409)" upload_expect 409 "$REG_A" "$(apkfile "$PLAIN" 1.1-r0)"
mx_check "other bytes for an existing version are refused (409)" upload_expect 409 "$REG_A" "$WORK/apks-other/${PLAIN}-1.0-r0.apk"
mx_check "the original package is byte-identical after those refusals" stored_is_built
mx_check "an unsigned package is refused where keys are registered (422)" upload_expect 422 "$REG_A" "$(apkfile "$UNS" 1.0-r0)" 'not signed'
mx_check "a package signed by a key kurra does not know is refused (422)" upload_expect 422 "$REG_A" "$(apkfile "$BADSIG" 1.0-r0)" 'signature|key'
mx_check "a file that is not an apk is refused (422)" upload_expect 422 "$REG_A" "$WORK/apks/${NS}-junk-1.0-r0.apk"
mx_check "a write method on a package route is refused" test "$(mx_curl -o /dev/null -w '%{http_code}' -X PUT -d x -H "Authorization: ${MX_BASIC}" "$POOL1")" -ge 400
mirror_upload_refused() { upload_expect 409 "$REG_M" "$(apkfile "$PLAIN" 1.0-r0)"; }
mx_check "the admin upload route refuses a mirror (409)" mirror_upload_refused
mx_check "an upload of a ~2 MiB package is rejected with 413 (the stack sets 1 MiB)" upload_expect 413 "$REG_B" "$(apkfile "$BIG" 1.0-r0)"

# ------------------------------------------------- remove, restore, purge
pkgs() { echo "${T}/registries/$1/apk-packages"; } # REGISTRY
body_json() { jq -cn --arg n "$1" --arg v "$2" '{name: $n, version: $v, reason: "matrix"}'; } # NAME VERSION
remove() { [ "$(admin POST "$(pkgs "$1")/remove" "$(body_json "$2" "$3")")" = 200 ]; }   # REGISTRY NAME VERSION
restore() { [ "$(admin POST "$(pkgs "$1")/restore" "$(body_json "$2" "$3")")" = 200 ]; }
purge() { [ "$(admin POST "$(pkgs "$1")/purge" "$(body_json "$2" "$3")")" = 200 ]; }
POOL_RM="$(pkg_url "$SA" "$RMP" 1.0-r0)"
mx_check "upload the package that will be removed and sign it" publish "$REG_A" "$RMP" 1.0-r0
mx_check "the same name in registry B is a separate package" upload_ok "$REG_B" "$(apkfile "$RMP" 1.0-r0)"
both "apk installs the package that will be removed" installs "$(conf "$SA")" "${RMP}=1.0-r0" "$RMP" "${RMP}@1.0-r0"
for v in 320 3; do CLIENT=$v; mx_check "[alpine ${v}] apk holds the index that lists it" client "$(conf "$SA")" "apk update >/dev/null"; done
mx_check "admin removal answers 200" remove "$REG_A" "$RMP" 1.0-r0
removed_file_gone() { http 404 "$POOL_RM" && http 404 -I "$POOL_RM"; }
mx_check "the removed package's file is a 404 at once, on GET and HEAD" removed_file_gone
stale_index_install() { CK_KEEP=1 client "$(conf "$SA")" "apk del ${RMP} >/dev/null 2>&1; apk add ${RMP} 2>&1"; }
both_fails "an install from the index apk already holds fails on the download (404)" '404|Not Found|temporary error|UNAVAILABLE|failed' stale_index_install
mx_check "the removed version is never uploaded again (409)" upload_expect 409 "$REG_A" "$(apkfile "$RMP" 1.0-r0)"
mx_check "the tenant signs the snapshot that leaves the package out" sign "$REG_A"
removed_not_listed() {
  ! index_text "$SA" x86_64 | grep -q "^P:${RMP}\$"
}
mx_check "the new index no longer lists the removed package" removed_not_listed
# The failed add leaves the name in world; clear it so later installs are not blocked by it.
fresh_add_fails() { client "$(conf "$SA")" "apk update >/dev/null; rc=0; apk add ${RMP} 2>&1 || rc=\$?; sed -i '/${RMP}/d' /etc/apk/world; exit \$rc"; }
both_fails "an install after a fresh update fails: the package is unknown" 'unable to select|no such package|not found' fresh_add_fails
mx_check "the same name in registry B is still served" http 200 "$(pkg_url "$SB" "$RMP" 1.0-r0)"
mx_check "another package of registry A still installs" installs "$(conf "$SA")" "$PLAIN" "$PLAIN" "${PLAIN}@1.1-r0"
mx_check "admin restore answers 200" restore "$REG_A" "$RMP" 1.0-r0
mx_check "the restored file is served again" http 200 "$POOL_RM"
mx_check "the tenant signs the snapshot that lists it again" sign "$REG_A"
both "after the restore the install works again" installs "$(conf "$SA")" "${RMP}=1.0-r0" "$RMP" "${RMP}@1.0-r0"
mx_check "restoring a package that is not removed is refused (409)" test "$(admin POST "$(pkgs "$REG_A")/restore" "$(body_json "$RMP" 1.0-r0)")" = 409
mx_check "removing a package that was never uploaded is a 404" test "$(admin POST "$(pkgs "$REG_A")/remove" "$(body_json "${RMP}-none" 1.0-r0)")" = 404

mx_check "upload the package that will be purged and sign it" publish "$REG_A" "$RMQ" 1.0-r0
POOL_RQ="$(pkg_url "$SA" "$RMQ" 1.0-r0)"
mx_check "purging a package that is not removed is refused (409)" test "$(admin POST "$(pkgs "$REG_A")/purge" "$(body_json "$RMQ" 1.0-r0)")" = 409
mx_check "admin removal of it answers 200" remove "$REG_A" "$RMQ" 1.0-r0
mx_check "admin purge answers 200" purge "$REG_A" "$RMQ" 1.0-r0
mx_check "a purged package stays a 404" http 404 "$POOL_RQ"
mx_check "a purged package cannot be restored (409)" test "$(admin POST "$(pkgs "$REG_A")/restore" "$(body_json "$RMQ" 1.0-r0)")" = 409
mx_check "a purged version is never uploaded again (409)" upload_expect 409 "$REG_A" "$(apkfile "$RMQ" 1.0-r0)"
mx_check "the purge can be repeated" purge "$REG_A" "$RMQ" 1.0-r0

# ------------------------------------------------------------------- mirror
UPSTREAM_PKG="${BASE}/apk/${SM}/${BRANCH}/main/x86_64/${UPN}-1.0-r0.apk"
both "apk installs through the mirror with the upstream's key" \
  installs "$(conf "$SM" "$UPSTREAM_KEY" "$UPSTREAM_KEY")" "$UPN" "$UPN" "${UPN}@1.0-r0"
mirror_wrong_key() { refused "$(conf "$SM" "$TENANT_KEY" "$UPSTREAM_KEY")" "$UPN"; }
both_fails "another key under the upstream's key name refuses the mirror's index (it is the signed upstream bytes)" 'BAD signature|UNTRUSTED' mirror_wrong_key
mirror_index_bytes() {
  [ "$(curl -sf "http://localhost:${FAKE_PORT}/${BRANCH}/main/x86_64/APKINDEX.tar.gz" | sha256)" = "$(authed "$(repo_url "$SM")/x86_64/APKINDEX.tar.gz" | sha256)" ]
}
mx_check "the mirror's index is the upstream's signed bytes" mirror_index_bytes
mirror_validators() {
  local etag
  etag="$(mx_header etag -H "Authorization: ${MX_BASIC}" "$(repo_url "$SM")/x86_64/APKINDEX.tar.gz")"
  [ -n "$etag" ] || { echo "no ETag on the mirror's index"; return 1; }
  http 304 -H "If-None-Match: ${etag}" "$(repo_url "$SM")/x86_64/APKINDEX.tar.gz" || return 1
  http 200 -I "$(repo_url "$SM")/x86_64/APKINDEX.tar.gz"
}
mx_check "the mirror's index answers HEAD and a conditional request" mirror_validators
mx_check "HEAD on a mirrored package is 405" http 405 -I "$UPSTREAM_PKG"
package_fetched_once() {
  authed -o /dev/null "$UPSTREAM_PKG" && authed -o /dev/null "$UPSTREAM_PKG" || return 1
  [ "$(fake_requests | grep -c "^GET /${BRANCH}/main/x86_64/${UPN}-1.0-r0.apk ")" = 1 ] \
    || { echo "the upstream saw the package more than once"; fake_requests | grep "${UPN}"; return 1; }
}
mx_check "a mirrored package is cached: the upstream was asked for it once" package_fetched_once
mirror_unknown_path() { http 404 "${BASE}/apk/${SM}/${BRANCH}/main/x86_64/not-an-apk.txt"; }
mx_check "a path that is neither an index nor a package is a 404" mirror_unknown_path
mx_check "apk installs through the mirror with an upstream credential" \
  installs "$(conf "$SC" "$UPSTREAM_KEY" "$UPSTREAM_KEY")" "$UPC" "$UPC" "${UPC}@1.0-r0"
credential_seen() {
  local reqs
  reqs="$(fake_requests)"
  printf '%s\n' "$reqs" | grep -q "^GET /${BRANCH}/main/x86_64/${UPC}-1.0-r0.apk auth=yes" || { echo "the package request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /${BRANCH}/main/x86_64/APKINDEX.tar.gz auth=yes" || { echo "no index request carried Authorization"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the upstream's index and package" credential_seen
no_auth_for_plain_mirror() { ! fake_requests | grep -E "^GET /${BRANCH}/main/x86_64/${UPN}-" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent no Authorization for its package" no_auth_for_plain_mirror
only_the_credential() {
  local seen
  seen="$(curl -sf "http://localhost:${FAKE_PORT}/__auths" | jq -r '.[]')"
  [ "$seen" = "$UPSTREAM_CRED_AUTH" ] || { echo "upstream saw: ${seen}"; return 1; }
}
mx_check "the only Authorization value the upstream saw is the mirror's credential, never the client's token" only_the_credential

# ------------------------------------------------------- ever-hosted deny
SHADOW_URL="${BASE}/apk/${SM}/${BRANCH}/main/x86_64/${SHADOW}-9.0-r0.apk"
mx_check "the mirror serves the public package and caches it" authed -o /dev/null "$SHADOW_URL"
mx_check "uploading that public name to hosted registry B is refused until an override is recorded (409)" \
  upload_expect 409 "$REG_B" "$(apkfile "$SHADOW" 1.0-r0)" 'already|override|cache holds|lists'
record_override() {
  local got
  got="$(admin PUT "${T}/shadow-overrides" "{\"ecosystem\":\"apk\",\"name\":\"${SHADOW}\"}")"
  [ "$got" = 200 ] || { echo "override answered '${got}'"; return 1; }
}
mx_check "a registries:admin override for the name is recorded" record_override
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=apk&name=${SHADOW}'"
mx_check "the upload to hosted registry B now succeeds" upload_ok "$REG_B" "$(apkfile "$SHADOW" 1.0-r0)"
mx_check "the cached public package is now a 403 on the mirror" http 403 "$SHADOW_URL"
shadow_denied() {
  local slug
  for slug in "$SM" "$SC"; do
    http 403 "${BASE}/apk/${slug}/${BRANCH}/main/x86_64/${SHADOW}-9.0-r0.apk" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry uploaded" shadow_denied
mirror_other_ok() { installs "$(conf "$SM" "$UPSTREAM_KEY" "$UPSTREAM_KEY")" "$UPN" "$UPN" "${UPN}@1.0-r0"; }
both "another package of the mirror is still served" mirror_other_ok

# ------------------------------------------------------- revoked signing key
# A package the mirror has cached and verified stops passing a policy that
# requires a signature once the key that signed it is revoked.
REG_R="$(create_registry "{\"ecosystem\":\"apk\",\"kind\":\"mirror\",\"slug\":\"${SR}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
R_PKG="${BASE}/apk/${SR}/${BRANCH}/main/x86_64/${UPR}-1.0-r0.apk"
POLICY_OWN="$(mx_api "${T}/settings?include=own" | jq -c '.own')"
policy_restore() { mx_api -o /dev/null -X PUT -d "{\"settings\":${POLICY_OWN}}" "${T}/settings"; }
mx_on_exit policy_restore
policy_set() { # MODE
  local body
  body="$(printf '%s' "$POLICY_OWN" | jq -c --arg m "$1" '{settings: (. + {signature_policy: $m})}')"
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$body" "${T}/settings")" = 204 ]
}
register_upstream_key() {
  jq -Rs --arg l "$UPSTREAM_KEY" '{key_type: "rsa", public_key: ., label: $l}' <"$WORK/pub/${UPSTREAM_KEY}" |
    mx_api -X POST -d @- "${T}/registries/${REG_R}/signing-keys" |
    jq -r '(.data // .) | if type == "array" then .[0].id else .id end // empty' >"$WORK/revoke-key-id"
  [ -s "$WORK/revoke-key-id" ]
}
revoke_upstream_key() { [ "$(admin POST "${T}/registries/${REG_R}/signing-keys/$(cat "$WORK/revoke-key-id")/revoke")" = 200 ]; }
upstream_pulls() { fake_requests | grep -c "^GET /${BRANCH}/main/x86_64/${UPR}-1.0-r0.apk " || true; }
served_from_cache() {
  local before
  before="$(upstream_pulls)"
  http 200 "$R_PKG" || return 1
  [ "$(upstream_pulls)" = "$before" ] || { echo "the upstream saw the package again"; fake_requests | grep "${UPR}"; return 1; }
}
mx_check "revoke: the tenant requires a signature for apk" policy_set require
mx_check "revoke: a mirror with no registered key refuses the package (451)" http 451 "$R_PKG"
mx_check "revoke: the upstream's signing key is registered on the mirror" register_upstream_key
mx_check "revoke: the mirror serves a package its registered key signed" http 200 "$R_PKG"
mx_check "revoke: the cached package is served again, without the upstream" served_from_cache
mx_check "revoke: the key is revoked" revoke_upstream_key
mx_check "revoke: the cached package is refused on the next pull (451)" http 451 "$R_PKG"
mx_check "revoke: it stays refused (451)" http 451 "$R_PKG"
mx_check "revoke: the tenant's policy is put back" policy_restore

# ============================================================ blocked versions
# A manual block on one version of a hosted package leaves it out of the
# rebuilt index (registry B signs nothing, so the next read rebuilds it) and
# refuses its file with 451. A mirror's index is the upstream's signed bytes
# and still lists the version; only its download is refused. Both are judged
# by the package name and its pkgver.
mx_on_exit "mx_unblock apk true '${BLK}' 2.0-r0"
mx_on_exit "mx_unblock apk false '${UPN}' 1.0-r0"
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
index_versions() { # SLUG NAME: the versions of NAME in the served x86_64 index
  index_text "$1" x86_64 | awk -v n="$2" '/^P:/ {p = substr($0, 3)} /^V:/ && p == n {print substr($0, 3)}' | sort | tr '\n' ' '
}
BLK_CONF="$(NOKEY "$SB")"
MIRROR_CONF="$(conf "$SM" "$UPSTREAM_KEY" "$UPSTREAM_KEY")"
mx_check "upload the first version of the package to be blocked (1.0-r0)" upload_ok "$REG_B" "$(apkfile "$BLK" 1.0-r0)"
mx_check "upload the second version (2.0-r0)" upload_ok "$REG_B" "$(apkfile "$BLK" 2.0-r0)"
both "before the block apk installs the newest version" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@2.0-r0" --allow-untrusted
mx_check "blocking 2.0-r0 answers 201" expect_value 201 mx_block apk true "$BLK" 2.0-r0
mx_check "the blocked version's file is refused (451) with the reason" refused_451 "$(pkg_url "$SB" "$BLK" 2.0-r0)"
blocked_not_listed() {
  local v
  v="$(index_versions "$SB" "$BLK")"
  case "$v" in *2.0-r0*) echo "the index lists the blocked version: ${v}"; return 1 ;; esac
}
mx_check "the rebuilt index no longer lists 2.0-r0" blocked_not_listed
mx_check "the rebuilt index still lists 1.0-r0" expect_value "1.0-r0 " index_versions "$SB" "$BLK"
both "with 2.0-r0 blocked the plain install gets 1.0-r0" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@1.0-r0" --allow-untrusted
blocked_pinned() { installs "$BLK_CONF" "${BLK}=2.0-r0" "$BLK" "${BLK}@2.0-r0" --allow-untrusted; }
both_fails "installing the blocked version by number fails as not available" 'unable to select|no such package|constraint|not found' blocked_pinned
mx_check "unblocking answers 204" expect_value 204 mx_unblock apk true "$BLK" 2.0-r0
both "after the unblock the plain install gets 2.0-r0 again" installs "$BLK_CONF" "$BLK" "$BLK" "${BLK}@2.0-r0" --allow-untrusted
mx_check "the unblocked file is served again" http 200 "$(pkg_url "$SB" "$BLK" 2.0-r0)"

mx_check "blocking the mirror's package answers 201" expect_value 201 mx_block apk false "$UPN" 1.0-r0
mx_check "the mirror's file is refused (451) with the reason" refused_451 "$UPSTREAM_PKG"
mirror_still_listed() { expect_value "1.0-r0 " index_versions "$SM" "$UPN"; }
mx_check "the mirror's signed index still lists the blocked version" mirror_still_listed
mirror_blocked_install() { installs "$MIRROR_CONF" "${UPN}=1.0-r0" "$UPN" "${UPN}@1.0-r0"; }
both_fails "apk installing the blocked mirrored version fails at the download (451)" '451|IO ERROR|unrecognized server error' mirror_blocked_install
mx_check "unblocking the mirror's package answers 204" expect_value 204 mx_unblock apk false "$UPN" 1.0-r0
both "after the unblock apk installs through the mirror again" installs "$MIRROR_CONF" "$UPN" "$UPN" "${UPN}@1.0-r0"

# ================================================================ delivery mode
# apk-tools sends its credentials again to a redirect target, which object
# storage rejects, so apk registries are proxy only: the API refuses redirect
# on a registry, and a tenant that is set to redirect still streams apk.
mx_dlv_tenant_init
mx_check "delivery: the API refuses redirect on a hosted apk registry (422)" mx_dlv_refused "$REG_A"
mx_check "delivery: the API refuses redirect on an apk mirror (422)" mx_dlv_refused "$REG_M"
mx_check "delivery: the tenant accepts the redirect delivery mode" mx_dlv_tenant redirect
dl_streams() {
  mx_expect_streamed -H "Authorization: ${MX_BASIC}" "$(pkg_url "$SA" "$PLAIN" 1.0-r0)" &&
    mx_expect_streamed -H "Authorization: ${MX_BASIC}" "$UPSTREAM_PKG"
}
mx_check "delivery: with the tenant on redirect, an apk file of either kind still answers 200 itself" dl_streams
dl_apk() { # CONF PACKAGE MARKER EXPECTED: apk add after an empty cache
  local got
  got="$(client "$1" "apk update >/dev/null; rm -rf /var/cache/apk/*.apk; apk add $2 >/dev/null; cat $(marker "$3")" 2>&1)" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$(printf '%s' "$got" | tail -n 1)" = "$4" ] || { echo "got '${got}', expected '${4}'"; return 1; }
}
for v in 320 3; do
  CLIENT=$v
  mx_check "[alpine ${v}] delivery proxy only: apk installs a hosted package with the tenant on redirect, storage untouched" \
    mx_dlv_proxy_only "$REG_A" dl_apk "$(conf "$SA")" "${PLAIN}=1.0-r0" "$PLAIN" "${PLAIN}@1.0-r0"
  mx_check "[alpine ${v}] delivery proxy only: apk installs through the mirror with the tenant on redirect, storage untouched" \
    mx_dlv_proxy_only "$REG_M" dl_apk "$(conf "$SM" "$UPSTREAM_KEY" "$UPSTREAM_KEY")" "$UPN" "$UPN" "${UPN}@1.0-r0"
done
mx_dlv_tenant_reset

mx_finish
