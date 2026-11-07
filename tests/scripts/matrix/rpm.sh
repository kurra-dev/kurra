#!/usr/bin/env bash
# RPM repositories against hosted and mirror registries, with the real dnf5
# (fedora:latest) and dnf4 / yum (rockylinux:9) clients in containers. Each
# run creates three hosted registries (one with tenant signing) and two
# mirrors (one with an upstream credential) of a throwaway fake repository made
# by createrepo_c: nothing reaches a public mirror. Packages are built with
# rpmbuild in a fedora container. Every client runs in a fresh container, so
# its HOME, configuration and metadata cache are its own.
#   publish/install: an admin API upload, install by name and pinned, upgrade,
#     repoquery; the repository URL and every package URL carry /rpm/<slug>/;
#     the stored package equals the bytes rpmbuild made (also HEAD and Range);
#     an rpm 6 package; a file dependency, a Requires and a Conflicts between
#     hosted packages
#   writes: a duplicate upload (same bytes, other bytes, other epoch) is
#     refused and keeps the original; strict mode refuses an unreserved name
#     until it is reserved; a package that obsoletes a name another registry
#     reserves is accepted with a warning; the repository routes refuse writes
#   withdrawal: rpm has no yank, unlist or deprecate, so an admin removal is the
#     only way; a removed package leaves the metadata, its file is a 404 and
#     the pinned install fails until the restore route brings it back; under
#     tenant signing the signed listing still names it until the tenant signs
#   signing: with signing=tenant dnf installs with repo_gpgcheck=1 only after
#     the tenant signed the pending repomd.xml
#   isolation: the same name in two hosted registries is two packages
#   mirrors: dnf and yum install through a mirror with and without a credential
#     (sent to the upstream's own host only, never the host a package is
#     redirected to, and never the client's own token); a name a hosted
#     registry published is 403 on every mirror, cached copies included; a
#     mirror refuses uploads and writes
#   limits: an oversize upload is 413
# A removed package can never be uploaded again, so each run leaves uniquely
# named packages on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

FEDORA_IMG="fedora:latest"
ROCKY_IMG="rockylinux:9"
PY_IMG="python:3-alpine"
mx_pull "$FEDORA_IMG"
mx_pull "$ROCKY_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
mx_on_exit "docker run --rm -v '${WORK}:/work' --entrypoint sh alpine/socat -c 'rm -rf /work/* /work/.[!.]*'"
T="/api/v1/tenants/${MX_TENANT_ID}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-rpm-a-${RUNID}"
SB="mx-rpm-b-${RUNID}"
SS="mx-rpm-s-${RUNID}"
SM="mx-rpm-m-${RUNID}"
SC="mx-rpm-c-${RUNID}"
NS="mxrpm${RUNID}"
PLAIN="${NS}-plain"
LIB="${NS}-lib"
APP="${NS}-app"
V6="${NS}-v6"
OBS="${NS}-obs"
RMP="${NS}-rm"
GONE="${NS}-gone"
SIGP="${NS}-sig"
SIGR="${NS}-sigrm"
BIG="${NS}-big"
BLK="${NS}-blk" # two versions, the newer blocked
STRICT="mxz${RUNID}-strict"
RSV="mxrsv${RUNID}-name"
TOOL="/usr/bin/mxtool${RUNID}"
UPN="mxup${RUNID}-n"
UPC="mxup${RUNID}-c"
UPF="far-mxup${RUNID}"
SHADOW="mxshadow${RUNID}-pub"
URL_A="${MX_BASE}/rpm/${SA}"
URL_B="${MX_BASE}/rpm/${SB}"
URL_S="${MX_BASE}/rpm/${SS}"
URL_M="${MX_BASE}/rpm/${SM}"
URL_C="${MX_BASE}/rpm/${SC}"
UPSTREAM_CRED_AUTH="Basic $(printf 'matrix:matrix-upstream-secret' | base64 | tr -d '\n')"

# Build every package, the upstream repository and a signing key in one
# container, so rpm-build is installed once per run.
mkdir -p "$WORK/rpms" "$WORK/up/Packages"
prep() {
  docker run --rm --name "kurra-matrix-rpmprep-${MX_RUN}" --label "kurra-matrix=${MX_RUN}" \
    -v "${WORK}:/work" -v "${PWD}/tests/scripts/matrix/files:/files:ro" "$FEDORA_IMG" bash -c "
set -e
dnf -q -y install rpm-build createrepo_c gnupg2 >/dev/null 2>&1
. /files/rpm-build.sh
R=/work/rpms
build \$R/plain1 ${PLAIN} 1.0 1
build \$R/plain2 ${PLAIN} 1.1 1
build \$R/plainb ${PLAIN} 2.0 1
TAG=-other build \$R/plain1x ${PLAIN} 1.0 1
EPOCH=1 build \$R/plain1e ${PLAIN} 1.0 1
FORMAT=6 build \$R/v6 ${V6} 1.0 1
BINFILE=${TOOL} build \$R/lib ${LIB} 1.0 1
REQUIRES='${LIB} >= 1.0,${TOOL}' SUGGESTS=${PLAIN} CONFLICTS=mxnever${RUNID} build \$R/app ${APP} 1.0 1
OBSOLETES=${RSV} build \$R/obs ${OBS} 1.0 1
build \$R/strict ${STRICT} 1.0 1
build \$R/rm1 ${RMP} 1.0 1
build \$R/rm2 ${RMP} 1.1 1
build \$R/gone ${GONE} 1.0 1
build \$R/goneb ${GONE} 2.0 1
build \$R/sig ${SIGP} 1.0 1
build \$R/sigr ${SIGR} 1.0 1
build \$R/shadow ${SHADOW} 1.0 1
build \$R/blk1 ${BLK} 1.0 1
build \$R/blk2 ${BLK} 2.0 1
BIGBYTES=2097152 build \$R/big ${BIG} 1.0 1
U=/work/up/Packages
TAG=-upstream build \$U ${SHADOW} 1.0 1
build \$U ${UPN} 1.0 1
build \$U ${UPC} 1.0 1
build \$U ${UPF} 1.0 1
createrepo_c -q /work/up
export GNUPGHOME=\$(mktemp -d)
gpg --batch --passphrase '' --quick-generate-key 'matrix ${RUNID} <matrix@kurra.test>' rsa2048 sign never 2>/dev/null
gpg --export --armor >/work/key.asc
gpg --export-secret-keys --armor >/work/secret.asc
chown -R $(id -u):$(id -g) /work
"
}
prep || fail_setup "could not build the packages"
[ -s "$WORK/key.asc" ] || fail_setup "no signing key"
chmod -R u+rwX "$WORK"

# The fake upstream, and a second instance on another port that the
# upstream redirects the far package to.
start_fake() { # NAME [REDIRECT_BASE] -> host port
  local ct="kurra-matrix-fakerpm-$1-${MX_RUN}"
  docker run -d --name "$ct" --label "kurra-matrix=${MX_RUN}" -p 8080 \
    -v "${PWD}/tests/scripts/matrix/files/fake-rpm-repo.py:/fake.py:ro" \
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
wait_fake "$FAKE_PORT" || fail_setup "fake rpm repository did not start"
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
CRED="$(mx_api -X POST -d "{\"name\":\"mx-rpm-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"rpm\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"rpm\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_S="$(create_registry "{\"ecosystem\":\"rpm\",\"kind\":\"hosted\",\"slug\":\"${SS}\",\"settings\":{\"signing\":\"tenant\"}}")"
REG_M="$(create_registry "{\"ecosystem\":\"rpm\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"rpm\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "${NS}-*")" = 201 ] || fail_setup "reserve ${NS}-*"
# Registries B and S upload names registry A also uses, so they run unreserved;
# B reserves the name the obsoleting package replaces.
for r in "$REG_B" "$REG_S"; do
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${r}")" = 200 ] \
    || fail_setup "turn strict mode off on ${r}"
done
[ "$(reserve "$REG_B" "$RSV")" = 201 ] || fail_setup "reserve ${RSV}"
PUBKEY="$(cat "$WORK/key.asc")"
[ "$(printf '%s' "$PUBKEY" | jq -Rs '{public_key: ., label: "matrix"}' |
  mx_api -o /dev/null -w '%{http_code}' -X POST -d @- "${T}/registries/${REG_S}/signing-keys")" = 201 ] \
  || fail_setup "register the signing key"

# ----------------------------------------------------------------- helpers
AUTH_TOKEN="$MX_TOKEN"
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
authed() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$@"; }
http() { mx_status "$1" -H "Authorization: ${MX_BASIC}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
pkgs() { echo "${T}/registries/$1/rpm-packages"; } # REGISTRY
rpmfile() { echo "$WORK/rpms/$1/$2-$3-$4.noarch.rpm"; } # DIR NAME VERSION RELEASE

# repo_text ID SLUG [REPO_GPGCHECK] [GPGKEY]: the contents of a .repo file.
repo_text() {
  printf '[%s]\nname=%s\nbaseurl=%s/rpm/%s/\nusername=x\npassword=%s\nsslcacert=/kurra-cert.pem\ngpgcheck=0\nrepo_gpgcheck=%s\nskip_if_unavailable=0\nmetadata_expire=0\n%s\n' \
    "$1" "$1" "$MX_BASE" "$2" "$AUTH_TOKEN" "${3:-0}" "${4:+gpgkey=$4}"
}
# rpm_run IMAGE REPOS SCRIPT: run SCRIPT in a fresh container whose only
# repository is REPOS; /work is the shared temp dir, read-only.
rpm_run() {
  MX_ARGS=(-v "${WORK}:/work:ro" -e "REPOS=$2")
  mx_client rpm "$1" bash -c 'rm -f /etc/yum.repos.d/*.repo; printf "%s" "$REPOS" >/etc/yum.repos.d/kurra.repo; '"$3"
}
# client SLUG SCRIPT [REPO_GPGCHECK] [GPGKEY]: dnf5 in the fedora image.
client() { rpm_run "$FEDORA_IMG" "$(repo_text kurra "$1" "${3:-0}" "${4:-}")" "$2"; }
# rocky SLUG SCRIPT: dnf4 and yum in the rocky image.
rocky() { rpm_run "$ROCKY_IMG" "$(repo_text kurra "$1")" "$2"; }

marker_of() { printf '%s' "$1"; } # NAME@VERSION-RELEASE written by rpm-build.sh
# installs RUN SLUG CLI SPEC NAME EXPECTED_MARKER: install SPEC and read the marker file.
installs() {
  local run="$1" slug="$2" cli="$3" spec="$4" name="$5" want="$6" got
  got="$("$run" "$slug" "set -e; out=\$($cli -y install $spec 2>&1) || { printf '%s\n' \"\$out\"; exit 1; }; cat /usr/share/kurra-matrix/$name")" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$(printf '%s' "$got" | tail -n 1)" = "$want" ] || { echo "got '${got}', expected '${want}'"; return 1; }
}
dnf_fails() { # RUN SLUG CLI SPEC: the install must fail; the output follows
  local run="$1" slug="$2" cli="$3" spec="$4"
  "$run" "$slug" "$cli -y install $spec 2>&1"
}
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}

upload() { # REGISTRY FILE -> HTTP status; the body lands in $WORK/last.json
  mx_api_form -o "$WORK/last.json" -w '%{http_code}' -F "rpm=@$2" "${T}/registries/$1/rpm-packages"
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
pub() { upload_ok "$1" "$(rpmfile "${@:2}")"; } # REGISTRY DIR NAME VERSION RELEASE
body_json() { # REGISTRY NAME VERSION RELEASE
  jq -cn --arg n "$2" --arg v "$3" --arg r "$4" '{name: $n, version: $v, release: $r, arch: "noarch"}'
}
remove() { [ "$(admin POST "$(pkgs "$1")/remove" "$(body_json "$@")")" = 200 ]; }
restore() { [ "$(admin POST "$(pkgs "$1")/restore" "$(body_json "$@")")" = 200 ]; }
pkg_url() { echo "$1/Packages/$2-$3-$4.noarch.rpm"; } # BASE NAME VERSION RELEASE

# --------------------------------------------------------------- versions
mx_check "dnf5 client (fedora)" expect_output '^dnf5 version 5' client "" "dnf --version"
mx_check "dnf4 client and yum (rockylinux 9)" expect_output '^4\.' rocky "" "yum --version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg s "$SS" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "rpm") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$s] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "three hosted registries and two mirrors exist through the admin API" registries_listed
wrong_token() { AUTH_TOKEN=not-a-token client "$SA" "dnf -y makecache 2>&1"; }
mx_check_fails "dnf with a wrong token is rejected" '401|usable url|failed to download' wrong_token

# --------------------------------------------- hosted registry A: publish
mx_check "upload a package (1.0-1)" pub "$REG_A" plain1 "$PLAIN" 1.0 1
mx_check "upload a second version (1.1-1)" pub "$REG_A" plain2 "$PLAIN" 1.1 1
mx_check "dnf5 installs the pinned version" installs client "$SA" dnf "${PLAIN}-1.0-1" "$PLAIN" "${PLAIN}@1.0-1"
mx_check "dnf5 installs the newest version by name" installs client "$SA" dnf "$PLAIN" "$PLAIN" "${PLAIN}@1.1-1"
upgrades() {
  local got
  got="$(client "$SA" "set -e; dnf -y install ${PLAIN}-1.0-1 >/dev/null 2>&1; dnf -y upgrade >/dev/null 2>&1; cat /usr/share/kurra-matrix/${PLAIN}")" || { printf '%s\n' "$got"; return 1; }
  [ "$got" = "${PLAIN}@1.1-1" ] || { echo "got '${got}'"; return 1; }
}
mx_check "dnf5 upgrade moves an installed 1.0-1 to 1.1-1" upgrades
mx_check "dnf4 (rockylinux 9) installs through yum" installs rocky "$SA" yum "${PLAIN}-1.0-1" "$PLAIN" "${PLAIN}@1.0-1"
repoquery_lists() { expect_output "${PLAIN}-0:1\.1-1" client "$SA" "dnf repoquery ${PLAIN} 2>&1"; }
mx_check "dnf5 repoquery lists the newest version" repoquery_lists
urls_have_prefix() {
  local out
  out="$(client "$SA" "dnf repoquery --location ${PLAIN} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "${URL_A}/Packages/${PLAIN}-1.1-1.noarch.rpm" || { echo "no URL under ${URL_A}:"; printf '%s\n' "$out"; return 1; }
}
mx_check "the package URL dnf prints is under /rpm/<slug>/" urls_have_prefix
repomd_ok() { authed "${URL_A}/repodata/repomd.xml" | grep -q '<repomd'; }
mx_check "repomd.xml is served under /rpm/<slug>/repodata/" repomd_ok
stored_is_built() {
  [ "$(authed "$(pkg_url "$URL_A" "$PLAIN" 1.0 1)" | sha256)" = "$(sha256 <"$(rpmfile plain1 "$PLAIN" 1.0 1)")" ]
}
mx_check "the registry serves the exact bytes rpmbuild made" stored_is_built
mx_check "HEAD on the package answers 200" http 200 -I "$(pkg_url "$URL_A" "$PLAIN" 1.0 1)"
range_ok() {
  [ "$(mx_curl -o /dev/null -w '%{http_code}' -H "Authorization: ${MX_BASIC}" -r 0-99 "$(pkg_url "$URL_A" "$PLAIN" 1.0 1)")" = 206 ]
}
mx_check "a Range request on the package answers 206" range_ok
mx_check "a package the registry does not have is a 404, not a fetch from another repository" \
  http 404 "$(pkg_url "$URL_A" "${NS}-nothing" 1.0 1)"
mx_check_fails "dnf cannot install a package the registry does not have" 'no match|unable to find' \
  dnf_fails client "$SA" dnf "${NS}-nothing"

# ------------------------------------------------------ rpm 6 and dependencies
mx_check "upload an rpm 6 package" pub "$REG_A" v6 "$V6" 1.0 1
mx_check "dnf5 installs the rpm 6 package" installs client "$SA" dnf "$V6" "$V6" "${V6}@1.0-1"
mx_check "upload the package that ships a file another package needs" pub "$REG_A" lib "$LIB" 1.0 1
mx_check "upload a package that requires that file and package, suggests and conflicts" pub "$REG_A" app "$APP" 1.0 1
deps_install() {
  local got
  got="$(client "$SA" "set -e; out=\$(dnf -y install ${APP} 2>&1) || { printf '%s\n' \"\$out\"; exit 1; }; cat /usr/share/kurra-matrix/${APP} /usr/share/kurra-matrix/${LIB}; test -x ${TOOL}")" \
    || { printf '%s\n' "$got"; return 1; }
  [ "$got" = "${APP}@1.0-1${LIB}@1.0-1" ] || { echo "got '${got}'"; return 1; }
}
mx_check "dnf5 resolves the file dependency and the Requires between hosted packages" deps_install
rocky_deps() {
  rocky "$SA" "set -e; out=\$(yum -y install ${APP} 2>&1) || { printf '%s\n' \"\$out\"; exit 1; }; test -x ${TOOL}"
}
mx_check "yum on rockylinux 9 resolves the same dependencies" rocky_deps

# ----------------------------------------------------- duplicate upload
mx_check "a duplicate upload of the same package is refused (409)" upload_expect 409 "$REG_A" "$(rpmfile plain1 "$PLAIN" 1.0 1)" 'already|exists|published'
same_bytes() { stored_is_built; }
mx_check "the original package is byte-identical after the duplicate upload" same_bytes
mx_check "different bytes for an existing version are refused too" upload_expect 409 "$REG_A" "$(rpmfile plain1x "$PLAIN" 1.0 1)" 'already|exists|published'
mx_check "the original package is byte-identical after the different-bytes upload" same_bytes
mx_check "another epoch for the same name, version and release is the same package (409)" upload_expect 409 "$REG_A" "$(rpmfile plain1e "$PLAIN" 1.0 1)" 'already|exists|published'

# ------------------------------------------------------------ strict mode
mx_check "strict mode refuses a name no reservation covers (403, names strict mode)" upload_expect 403 "$REG_A" "$(rpmfile strict "$STRICT" 1.0 1)" 'strict mode'
mx_check_fails "the refused package is not installable" 'no match|unable to find' dnf_fails client "$SA" dnf "$STRICT"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  upload_ok "$REG_A" "$(rpmfile strict "$STRICT" 1.0 1)"
}
mx_check "after reserving the name, the strict-mode upload succeeds" add_strict_reservation
mx_check "and dnf5 installs it" installs client "$SA" dnf "$STRICT" "$STRICT" "${STRICT}@1.0-1"
obsoletes_warns() {
  upload_ok "$REG_A" "$(rpmfile obs "$OBS" 1.0 1)" || return 1
  jq -e --arg c "$RSV" '[.warnings[]? | select(.kind == "reserved_capability" and .relation == "obsoletes" and .capability == $c)] | length == 1' \
    "$WORK/last.json" >/dev/null || { cat "$WORK/last.json"; return 1; }
}
mx_check "a package that obsoletes a name another registry reserves is accepted with a warning" obsoletes_warns

# ---------------------------------------------------- unsupported writes
mx_check "a write method on a hosted repository route is 405" http 405 -X PUT -d x "${URL_A}/repodata/repomd.xml"
mx_check "a mirror's repository route refuses a write (405)" http 405 -X PUT -d x "${URL_M}/repodata/repomd.xml"
mirror_upload_refused() { upload_expect 409 "$REG_M" "$(rpmfile plain1 "$PLAIN" 1.0 1)"; }
mx_check "the admin upload route refuses a mirror (409)" mirror_upload_refused
yank_is_absent() { # rpm has no yank, unlist or deprecate; the package stays served
  local got
  got="$(admin POST "$(pkgs "$REG_A")/yank" "$(body_json "$REG_A" "$PLAIN" 1.0 1)")"
  case "$got" in 404 | 405) ;; *) echo "a yank route answered ${got}"; return 1 ;; esac
  http 200 "$(pkg_url "$URL_A" "$PLAIN" 1.0 1)"
}
mx_check "there is no yank, unlist or deprecate: the only withdrawal is an admin removal" yank_is_absent

# ----------------------------------------------------- remove / restore
mx_check "upload the package used for removal (1.0-1)" pub "$REG_A" rm1 "$RMP" 1.0 1
mx_check "upload the package used for removal (1.1-1)" pub "$REG_A" rm2 "$RMP" 1.1 1
mx_check "dnf5 installs the version that will be removed" installs client "$SA" dnf "${RMP}-1.1-1" "$RMP" "${RMP}@1.1-1"
mx_check "admin removal of the newest version answers 200" remove "$REG_A" "$RMP" 1.1 1
mx_check "the removed package's file is a 404 at once" http 404 "$(pkg_url "$URL_A" "$RMP" 1.1 1)"
removed_listed_not() {
  local out
  out="$(client "$SA" "dnf repoquery ${RMP} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "${RMP}-0:1.0-1" && ! printf '%s' "$out" | grep -q "${RMP}-0:1.1-1"
}
mx_check "the removed version leaves the metadata; the older one is still listed" removed_listed_not
mx_check_fails "a pinned install of the removed version fails" 'no match|unable to find' dnf_fails client "$SA" dnf "${RMP}-1.1-1"
mx_check "the older version still installs" installs client "$SA" dnf "${RMP}-1.0-1" "$RMP" "${RMP}@1.0-1"
mx_check "the removed version can never be uploaded again (409)" upload_expect 409 "$REG_A" "$(rpmfile rm2 "$RMP" 1.1 1)"
mx_check "the admin restore route restores the version" restore "$REG_A" "$RMP" 1.1 1
mx_check "after the restore the pinned install works again" installs client "$SA" dnf "${RMP}-1.1-1" "$RMP" "${RMP}@1.1-1"

# -------------------------------- every version removed: no fall-through
mx_check "upload the package whose only version will be removed (registry A)" pub "$REG_A" gone "$GONE" 1.0 1
mx_check "upload a package of the same name to registry B (2.0-1)" pub "$REG_B" goneb "$GONE" 2.0 1
mx_check "admin removal of that version answers 200" remove "$REG_A" "$GONE" 1.0 1
gone_a_fails() { dnf_fails client "$SA" dnf "$GONE"; }
mx_check_fails "registry A no longer has the package and dnf does not look elsewhere" 'no match|unable to find' gone_a_fails
mx_check "registry B on its own serves its package" installs client "$SB" dnf "$GONE" "$GONE" "${GONE}@2.0-1"

# ------------------------------------------------- independent hosted names
mx_check "upload the same package name to hosted registry B (2.0-1)" pub "$REG_B" plainb "$PLAIN" 2.0 1
independent() {
  authed "$(pkg_url "$URL_B" "$PLAIN" 2.0 1)" -o /dev/null &&
    http 404 "$(pkg_url "$URL_B" "$PLAIN" 1.1 1)" && http 200 "$(pkg_url "$URL_A" "$PLAIN" 1.1 1)"
}
mx_check "the same name in two hosted registries is two independent packages" independent
mx_check "a client of registry B gets B's version" installs client "$SB" dnf "$PLAIN" "$PLAIN" "${PLAIN}@2.0-1"

# ------------------------------------------------------------ tenant signing
mx_check "upload to the registry with tenant signing (pending until signed)" pub "$REG_S" sig "$SIGP" 1.0 1
mx_check "a registry with tenant signing serves no repomd.xml before the first signature (404)" http 404 "${URL_S}/repodata/repomd.xml"
sign_pending() { # REGISTRY -> signs the pending repomd.xml with the throwaway key
  local rev
  mx_api_form -o "$WORK/pending.xml" -D "$WORK/pending.hdr" "${T}/registries/$1/rpm/pending-repomd" >/dev/null
  grep -qi '<repomd' "$WORK/pending.xml" || { echo "no pending repomd.xml"; return 1; }
  rev="$(awk 'BEGIN{IGNORECASE=1} /^x-kurra-snapshot-revision:/ {gsub(/\r/,""); print $2}' "$WORK/pending.hdr")"
  docker run --rm --label "kurra-matrix=${MX_RUN}" -v "${WORK}:/work" "$FEDORA_IMG" bash -c \
    "export GNUPGHOME=\$(mktemp -d); gpg --batch --import /work/secret.asc 2>/dev/null; gpg --batch --yes --detach-sign --armor -o /work/pending.asc /work/pending.xml; chown $(id -u):$(id -g) /work/pending.asc"
  [ "$(mx_api_form -o "$WORK/signed.json" -w '%{http_code}' -X PUT --data-binary "@$WORK/pending.asc" \
    "${T}/registries/$1/rpm/pending-repomd/signature?revision=${rev}")" = 200 ] \
    || { cat "$WORK/signed.json"; return 1; }
}
mx_check "the tenant signs the pending repomd.xml and kurra accepts the signature" sign_pending "$REG_S"
client_signed() { client "$1" "$2" 1 "file:///work/key.asc"; }
mx_check "dnf5 installs with repo_gpgcheck=1 against the signed repository" \
  installs client_signed "$SS" dnf "$SIGP" "$SIGP" "${SIGP}@1.0-1"
mx_check_fails "repo_gpgcheck=1 against a repository that is not signed is refused" 'gpg|signature|repomd\.xml' \
  dnf_fails client_signed "$SA" dnf "$PLAIN"
mx_check "upload a second package to the signed registry (pending)" pub "$REG_S" sigr "$SIGR" 1.0 1
mx_check "the tenant signs the new snapshot" sign_pending "$REG_S"
mx_check "dnf5 installs the second package under repo_gpgcheck=1" \
  installs client_signed "$SS" dnf "$SIGR" "$SIGR" "${SIGR}@1.0-1"
remove_signed() {
  local got
  got="$(admin POST "$(pkgs "$REG_S")/remove" "$(body_json "$REG_S" "$SIGR" 1.0 1)")"
  [ "$got" = 200 ] || { echo "removal answered ${got}"; return 1; }
}
mx_check "admin removal on the signed registry answers 200" remove_signed
mx_check "the removed file is a 404 while the signed repomd.xml still lists it" http 404 "$(pkg_url "$URL_S" "$SIGR" 1.0 1)"
signed_removed_fails() { client_signed "$SS" "dnf -y install ${SIGR} 2>&1"; }
mx_check_fails "dnf5 resolves the removed package from the signed listing and fails on the download" '404|failed to download|cannot download' \
  signed_removed_fails
mx_check "the package that was not removed still installs" installs client_signed "$SS" dnf "$SIGP" "$SIGP" "${SIGP}@1.0-1"

# ------------------------------------------------------------------- mirror
mx_check "dnf5 installs through the mirror without a credential" installs client "$SM" dnf "$UPN" "$UPN" "${UPN}@1.0-1"
mx_check "yum on rockylinux 9 installs through the mirror" installs rocky "$SM" yum "$UPN" "$UPN" "${UPN}@1.0-1"
mirror_urls() {
  local out
  out="$(client "$SM" "dnf repoquery --location ${UPN} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "${URL_M}/Packages/${UPN}-1.0-1.noarch.rpm" || { printf '%s\n' "$out"; return 1; }
}
mx_check "the mirror's package URL is under /rpm/<mirror>/" mirror_urls
mx_check "dnf5 installs through the mirror with an upstream credential (own-host package)" installs client "$SC" dnf "$UPC" "$UPC" "${UPC}@1.0-1"
mx_check "dnf5 installs a package the upstream redirects to a second host" installs client "$SC" dnf "$UPF" "$UPF" "${UPF}@1.0-1"
no_auth_seen() { # the mirror without a credential never sent one
  ! fake_requests | grep -E "^GET /Packages/${UPN}" | grep -q 'auth=yes'
}
mx_check "the mirror without a credential sent the upstream no Authorization header for its package" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests)"
  printf '%s\n' "$reqs" | grep -q "^GET /Packages/${UPC}-1.0-1.noarch.rpm auth=yes" || { echo "the package request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -q "^GET /repodata/repomd.xml auth=yes" || { echo "no repomd.xml request carried Authorization:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to its upstream's index and own packages" credential_seen
second_host_clean() {
  far_requests | grep -q "^GET /Packages/${UPF}-1.0-1.noarch.rpm " || { echo "the second host was never asked for the package"; far_requests; return 1; }
  ! far_requests | grep -q 'auth=yes' || { echo "the second host received Authorization:"; far_requests; return 1; }
}
mx_check "the package on a second host was fetched without Authorization" second_host_clean
only_the_credential() { # the client's kurra token never reaches the upstream
  local seen
  seen="$(curl -sf "http://localhost:${FAKE_PORT}/__auths" | jq -r '.[]')"
  [ "$seen" = "$UPSTREAM_CRED_AUTH" ] || { echo "upstream saw: ${seen}"; return 1; }
}
mx_check "the only Authorization value the upstream saw is the mirror's credential, never the client's token" only_the_credential
mx_check "HEAD on a mirrored package is 405" http 405 -I "$(pkg_url "$URL_M" "$UPN" 1.0 1)"

# ------------------------------------------------------- ever-hosted deny
mx_check "dnf5 installs the public name through the mirror, which caches it" installs client "$SM" dnf "$SHADOW" "$SHADOW" "${SHADOW}@1.0-1-upstream"
mx_check "the cached package is served from the mirror" http 200 "$(pkg_url "$URL_M" "$SHADOW" 1.0 1)"
mx_check "uploading that public name to hosted registry B is refused until an override is recorded (409)" \
  upload_expect 409 "$REG_B" "$(rpmfile shadow "$SHADOW" 1.0 1)" 'already|override|cache holds'
OVERRIDE_BODY="{\"ecosystem\":\"rpm\",\"name\":\"${SHADOW}\"}"
record_override() { [ "$(admin PUT "${T}/shadow-overrides" "$OVERRIDE_BODY")" = 200 ]; }
mx_check "a registries:admin override for the name is recorded" record_override
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=rpm&name=${SHADOW}'"
mx_check "the upload to hosted registry B now succeeds" upload_ok "$REG_B" "$(rpmfile shadow "$SHADOW" 1.0 1)"
shadow_denied() {
  local slug
  for slug in "$SM" "$SC"; do
    http 403 "${MX_BASE}/rpm/${slug}/Packages/${SHADOW}-1.0-1.noarch.rpm" || return 1
  done
}
mx_check "every mirror answers 403 for a name a hosted registry uploaded, the cached package included" shadow_denied
shadow_dnf() { dnf_fails client "$SM" dnf "$SHADOW"; }
mx_check_fails "dnf5 install through the mirror stops for that name (HTTP 403)" '403' shadow_dnf
shadow_yum() { dnf_fails rocky "$SM" yum "$SHADOW"; }
mx_check_fails "yum on rockylinux 9 stops for that name too" '403' shadow_yum
mx_check "the mirror still lists the name in its untouched metadata" \
  expect_output "$SHADOW" client "$SM" "dnf repoquery ${SHADOW} 2>&1"
mx_check "the hosted registry itself serves the name" installs client "$SB" dnf "$SHADOW" "$SHADOW" "${SHADOW}@1.0-1"
mx_check "another package of the mirror is still served" installs client "$SM" dnf "$UPN" "$UPN" "${UPN}@1.0-1"

# -------------------------------------------------------------- oversize
mx_check "an upload of a ~2 MiB package is rejected with 413 (the stack sets 1 MiB)" \
  upload_expect 413 "$REG_A" "$(rpmfile big "$BIG" 1.0 1)"
mx_check "the rejected oversize package was not stored (404)" http 404 "$(pkg_url "$URL_A" "$BIG" 1.0 1)"

# ============================================================ blocked versions
# A manual block on one version of a hosted package leaves it out of the
# rebuilt repodata (registry B signs nothing, so the next read rebuilds it) and
# refuses its file with 451. A mirror's repodata is the upstream's and still
# lists the version; only its download is refused. A hosted package is judged
# by its version-release.arch, a mirrored one by version-release.
mx_on_exit "mx_unblock rpm true '${BLK}' 2.0-1.noarch"
mx_on_exit "mx_unblock rpm false '${UPN}' 1.0-1"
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
mx_check "upload the first version of the package to be blocked (1.0-1)" pub "$REG_B" blk1 "$BLK" 1.0 1
mx_check "upload the second version (2.0-1)" pub "$REG_B" blk2 "$BLK" 2.0 1
mx_check "before the block dnf5 installs the newest version" installs client "$SB" dnf "$BLK" "$BLK" "${BLK}@2.0-1"
mx_check "blocking 2.0-1.noarch answers 201" expect_value 201 mx_block rpm true "$BLK" 2.0-1.noarch
mx_check "the blocked version's file is refused (451) with the reason" refused_451 "$(pkg_url "$URL_B" "$BLK" 2.0 1)"
mx_check "the other version's file is still served" http 200 "$(pkg_url "$URL_B" "$BLK" 1.0 1)"
blocked_not_listed() {
  local out
  out="$(client "$SB" "dnf repoquery ${BLK} 2>&1")" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -q "${BLK}-0:1.0-1" && ! printf '%s' "$out" | grep -q "${BLK}-0:2.0-1" || { printf '%s\n' "$out"; return 1; }
}
mx_check "the rebuilt repodata lists only 1.0-1 (dnf5 repoquery)" blocked_not_listed
mx_check "dnf5 installs the package by name and gets 1.0-1" installs client "$SB" dnf "$BLK" "$BLK" "${BLK}@1.0-1"
mx_check "yum on rockylinux 9 installs the package by name and gets 1.0-1" installs rocky "$SB" yum "$BLK" "$BLK" "${BLK}@1.0-1"
mx_check_fails "installing the blocked version by number fails as not available (dnf5)" 'no match|unable to find' \
  dnf_fails client "$SB" dnf "${BLK}-2.0-1"
mx_check_fails "installing the blocked version by number fails as not available (yum)" 'no match|unable to find' \
  dnf_fails rocky "$SB" yum "${BLK}-2.0-1"
mx_check "unblocking answers 204" expect_value 204 mx_unblock rpm true "$BLK" 2.0-1.noarch
mx_check "after the unblock the plain install gets 2.0-1 again" installs client "$SB" dnf "$BLK" "$BLK" "${BLK}@2.0-1"
mx_check "the unblocked file is served again" http 200 "$(pkg_url "$URL_B" "$BLK" 2.0 1)"

MIRROR_BLK_URL="$(pkg_url "$URL_M" "$UPN" 1.0 1)"
mx_check "blocking the mirror's package (1.0-1) answers 201" expect_value 201 mx_block rpm false "$UPN" 1.0-1
mx_check "the mirror's file is refused (451) with the reason" refused_451 "$MIRROR_BLK_URL"
mx_check "the mirror's repodata still lists the blocked version" \
  expect_output "${UPN}-0:1.0-1" client "$SM" "dnf repoquery ${UPN} 2>&1"
mx_check_fails "dnf5 installing the blocked mirrored version fails at the download (451)" '451|legal reasons' \
  dnf_fails client "$SM" dnf "$UPN"
mx_check_fails "yum on rockylinux 9 fails at the download too (451)" '451|legal reasons' \
  dnf_fails rocky "$SM" yum "$UPN"
mx_check "unblocking the mirror's package answers 204" expect_value 204 mx_unblock rpm false "$UPN" 1.0-1
mx_check "after the unblock dnf5 installs through the mirror again" installs client "$SM" dnf "$UPN" "$UPN" "${UPN}@1.0-1"

# ================================================================ delivery mode
# Hosted registry A (PLAIN 1.0-1) and the mirror (UPN 1.0-1, cached above),
# with dnf5 (fedora), dnf4 and yum (rockylinux 9). Every client is a new
# container, so its metadata and package caches are empty.
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="$(pkg_url "$URL_A" "$PLAIN" 1.0 1)"
DLV_MIRROR_URL="$(pkg_url "$URL_M" "$UPN" 1.0 1)"
DLV_HOSTED_SHA="$(sha256 <"$(rpmfile plain1 "$PLAIN" 1.0 1)")"
DLV_UPSTREAM_SHA="$(curl -sfL "http://localhost:${FAKE_PORT}/Packages/${UPN}-1.0-1.noarch.rpm" | sha256)"
dl_known() { [ -n "$DLV_HOSTED_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the reference hashes are known" dl_known

# DLV_CLIENTS: LABEL RUN CLI
DLV_CLIENTS=("dnf5 (fedora)|client|dnf" "dnf4 (rockylinux 9)|rocky|dnf" "yum (rockylinux 9)|rocky|yum")
for entry in "${DLV_CLIENTS[@]}"; do
  IFS='|' read -r label run cli <<<"$entry"
  mx_check "delivery proxy: ${label} installs a hosted package, storage untouched" mx_dlv_proxy "$REG_A" installs "$run" "$SA" "$cli" "${PLAIN}-1.0-1" "$PLAIN" "${PLAIN}@1.0-1"
  mx_check "delivery proxy: ${label} installs through the mirror, storage untouched" mx_dlv_proxy "$REG_M" installs "$run" "$SM" "$cli" "$UPN" "$UPN" "${UPN}@1.0-1"
done
mx_check "delivery redirect: the hosted rpm answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's rpm answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "${URL_A}/repodata/repomd.xml" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: repomd.xml streams (200) and an unauthenticated rpm GET is 401" dl_streams
mx_check "delivery redirect: the hosted rpm's bytes through the redirect are what rpmbuild made" mx_dlv_bytes "$DLV_HOSTED_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's rpm bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
for entry in "${DLV_CLIENTS[@]}"; do
  IFS='|' read -r label run cli <<<"$entry"
  mx_check "delivery redirect: ${label} installs a hosted package from storage (checksum from the repodata, no Authorization)" \
    mx_dlv_redirect "$REG_A" installs "$run" "$SA" "$cli" "${PLAIN}-1.0-1" "$PLAIN" "${PLAIN}@1.0-1"
  mx_check "delivery redirect: ${label} installs through the mirror from storage (no Authorization)" \
    mx_dlv_redirect "$REG_M" installs "$run" "$SM" "$cli" "$UPN" "$UPN" "${UPN}@1.0-1"
done

mx_finish
