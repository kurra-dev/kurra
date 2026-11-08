#!/usr/bin/env bash
# Go modules against hosted and mirror registries, with the real go command
# (golang images, GOPROXY with netrc Basic and GOAUTH) in containers. Each run
# creates two hosted registries and two mirrors (one with an upstream
# credential) of a throwaway fake module proxy whose zips sit on a second
# host: nothing reaches proxy.golang.org. The seeded go-proxy mirror is
# pointed at the fake for the run and restored at exit. Every go command gets
# its own HOME, GOPATH and module cache under a temp dir, never the host's.
# Go has no publish protocol, so modules are uploaded through the admin API.
#   upload/install: go get, go mod download and go run of an uploaded module
#     over netrc Basic, GOAUTH Basic and GOAUTH Bearer (two go versions); go's
#     errors name /go/<slug>/; a module depending on another hosted module,
#     an upper-case path, a /v2 path; validators, Range and the read-only
#     protocol
#   writes: a duplicate upload (same or different bytes) is refused and keeps
#     the original zip; a pseudo-version is refused; strict mode refuses an
#     unreserved path until it is reserved; a path a mirror's upstream serves
#     is refused until overridden
#   retract and deprecate: a retracted version stays served and go list
#     hides it; a Deprecated comment is read by go
#   removal: an admin removal makes the pinned download fail on a clean cache
#     and the version can never be uploaded again, until the restore route
#     brings it back; a purge cannot be restored
#   isolation: the same path in two hosted registries is two modules
#   mirrors: go through a mirror with and without a credential (sent to the
#     upstream's own host only, never to the host its zips are redirected
#     to, never the client's token); GOPROXY=hosted,mirror falls through on
#     the hosted 404; a path a hosted registry uploaded is 403 on every
#     mirror, cached copies included, and go does not fall through on it;
#     a mirror refuses an upload
#   limits: an oversize upload is 413
#   delivery mode: go (two versions) downloads a hosted module zip and a
#     mirrored one without touching storage in proxy mode; in redirect mode
#     the zip answers 307 to a presigned URL (.info, .mod and the lists
#     stream), go follows it with no Authorization and verifies the zip
#     against go.sum
# A removed version can never be uploaded again, so each run leaves uniquely
# named modules on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

GO_IMG="golang:latest"
GO_OLD="golang:1.26"
PY_IMG="python:3-alpine"
mx_pull "$GO_IMG"
mx_pull "$GO_OLD"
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
SA="mx-go-a-${RUNID}"
SB="mx-go-b-${RUNID}"
SM="mx-go-m-${RUNID}"
SC="mx-go-c-${RUNID}"
URL_A="${MX_BASE}/go/${SA}"
URL_B="${MX_BASE}/go/${SB}"
URL_M="${MX_BASE}/go/${SM}"
URL_C="${MX_BASE}/go/${SC}"
URL_SEED="${MX_BASE}/go/go-proxy"
NS="example.com/mx${RUNID}" # reserved by registry A
PLAIN="${NS}/plain"
APP="${NS}/app"
UPPER="${NS}/Upper"
V2="${NS}/twice/v2"
RETR="${NS}/retr"
DEPR="${NS}/depr"
YK="${NS}/removed"
PG="${NS}/purged"
BIG="${NS}/big"
STRICT="example.com/mxz${RUNID}/strict"
PUBN="example.com/mxpub${RUNID}/lib"
SHADOW="example.com/mxshadow${RUNID}/lib"
UPN="example.com/mxupn${RUNID}/lib"
UPC="example.com/mxupc${RUNID}/lib"

# Fake upstream: a proxy port and a files port, both reached by kurra through
# the host gateway (allowlisted by stack.sh). The zips are redirected to the
# gateway's literal address, a different host from the proxy's name.
FAKE_CT="kurra-matrix-fakego-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-go-proxy.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "$UPN" "$UPC" "$SHADOW" "$PUBN" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake module proxy did not start"
GATEWAY_IP="$(docker exec kurra-matrix-kurra getent ahostsv4 host.docker.internal 2>/dev/null | awk 'NR==1{print $1}' || true)"
FILES_HOST="${GATEWAY_IP:-host.docker.internal}"
curl -sf -o /dev/null -X PUT -d "http://${FILES_HOST}:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake module proxy"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

# The seeded go-proxy mirror points at the public proxy, which the public-name
# check would ask on every first upload: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries?limit=200" | jq -r '.data[] | select(.ecosystem=="go" and .slug=="go-proxy") | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded go-proxy mirror"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "{\"upstream_url\":\"${UPSTREAM_URL}\"}" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded go-proxy mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://proxy.golang.org\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-go-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"matrix\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"go\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"go\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"go\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}")"
create_registry "{\"ecosystem\":\"go\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$NS")" = 201 ] || fail_setup "reserve ${NS}"
# Registry B uploads paths registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
# SHADOW is served by the mirrors' upstream, so uploading it needs the override.
OVERRIDE_BODY="{\"ecosystem\":\"go\",\"name\":\"${SHADOW}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=go&name=${SHADOW}'"

mkdir -p "$WORK/home" "$WORK/zips" "$WORK/src"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

# ----------------------------------------------------------------- helpers
GH=          # module cache name (default: main); a new name is a clean cache
AUTH=netrc   # netrc | basic | bearer | none
GP="$URL_A"  # GOPROXY
IMG="$GO_IMG"
# goc CMD: run `bash -c CMD` in a go container with its own HOME and module
# cache; /work is the shared temp dir. Credentials: netrc Basic (go matches the
# machine against host:port), or a GOAUTH command that prints a header.
goc() {
  local pre header=""
  case "$AUTH" in
    netrc) pre='printf "machine localhost:8080 login x password %s\n" "$KURRA_PASSWORD" > $HOME/.netrc; chmod 600 $HOME/.netrc' ;;
    basic) pre='rm -f $HOME/.netrc; export GOAUTH="sh /goauth.sh"'; header="Authorization: ${MX_BASIC}" ;;
    bearer) pre='rm -f $HOME/.netrc; export GOAUTH="sh /goauth.sh"'; header="Authorization: Bearer ${MX_TOKEN}" ;;
    *) pre='rm -f $HOME/.netrc' ;;
  esac
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -v "${MX_ROOT}/tests/scripts/matrix/files/goauth.sh:/goauth.sh:ro" -w /work
    -e HOME=/work/home -e "GOPATH=/work/gopath/${GH:-main}" -e GOCACHE=/work/gocache -e "GOFLAGS=-mod=mod -modcacherw"
    -e GOTOOLCHAIN=local -e GONOSUMDB=example.com -e "GOPROXY=${GP}"
    -e "KURRA_PASSWORD=${KURRA_PW:-$MX_TOKEN}" -e "KURRA_AUTH_HEADER=${header}")
  mx_client go "$IMG" bash -c "${pre}; $1"
}
fresh() { echo "c${RANDOM}${RANDOM}"; } # a clean module cache name

# proj DIR MODULE: a consumer module whose main prints MODULE's Value.
proj() {
  rm -rf "${WORK:?}/$1" "${WORK:?}/gopath/$1"
  mkdir -p "$WORK/$1"
  printf 'module app\n\ngo 1.21\n' >"$WORK/$1/go.mod"
  printf 'package main\n\nimport (\n\t"fmt"\n\tm "%s"\n)\n\nfunc main() { fmt.Println(m.Value) }\n' "$2" >"$WORK/$1/main.go"
}
getmod() { GH="${GH:-$1}" goc "cd $1 && go get $2@$3"; } # DIR MODULE VERSION; the module cache is the project's own
runs() { # DIR EXPECTED: the consumer builds and prints EXPECTED
  local out
  out="$(GH="${GH:-$1}" goc "cd $1 && go run .")" || { printf '%s\n' "$out"; return 1; }
  [ "$out" = "$2" ] || { echo "got '${out}', expected '$2'"; return 1; }
}
# mkmod NAME MODULE VERSION VALUE [GOMOD_AFTER] [GOMOD_BEFORE] [SOURCE]: a
# module source tree and its zip ($WORK/zips/NAME.zip).
mkmod() {
  local dir="$WORK/src/$1/$2@$3"
  rm -rf "${WORK:?}/src/$1" "$WORK/zips/$1.zip"
  mkdir -p "$dir"
  printf '%s\nmodule %s\n\ngo 1.21\n%s\n' "${6:-}" "$2" "${5:-}" >"$dir/go.mod"
  printf '%s' "${7:-$(printf 'package lib\n\nconst Value = "%s"\n' "$4")}" >"$dir/lib.go"
}
zipmod() { (cd "$WORK/src/$1" && zip -qrD "$WORK/zips/$1.zip" "$2@$3"); } # NAME MODULE VERSION
build() { mkmod "$@" && zipmod "$1" "$2" "$3"; }                         # NAME MODULE VERSION VALUE ...
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }

upload_code() { # REG MODULE VERSION ZIP [curl -F args...] -> HTTP status; body in $WORK/last-body
  local reg="$1" mod="$2" ver="$3" zip="$4"
  shift 4
  mx_api_form -o "$WORK/last-body" -w '%{http_code}' -X POST -F "module=${mod}" -F "version=${ver}" \
    -F "zip=@${zip}" "$@" "${T}/registries/${reg}/go-modules"
}
expect_upload() { # EXPECTED REG MODULE VERSION NAME [curl -F args...]
  local want="$1" reg="$2" mod="$3" ver="$4" name="$5" got
  shift 5
  got="$(upload_code "$reg" "$mod" "$ver" "$WORK/zips/${name}.zip" "$@")"
  [ "$got" = "$want" ] || { echo "upload answered ${got}, expected ${want}"; cat "$WORK/last-body"; return 1; }
}
body_has() { grep -Eqi "$1" "$WORK/last-body" || { echo "body did not match /$1/:"; cat "$WORK/last-body"; return 1; }; }
dl() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$1/$2/@v/$3.$4"; } # URL MODULE VERSION EXT
dl_sha() { dl "$@" | sha256; }
http() { mx_status "$1" -H "Authorization: ${MX_BASIC}" "${@:2}"; } # EXPECTED CURL_ARGS...
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
modop() { admin POST "${T}/registries/${REG_A}/go-modules/$1" "{\"module\":\"$2\",\"version\":\"$3\",\"reason\":\"matrix\"}"; } # OP MODULE VERSION
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}

# --------------------------------------------------------------- versions
mx_check "go client (golang:latest)" expect_output '^go version go1\.' goc "go version"
IMG="$GO_OLD" mx_check "go client (golang:1.26)" expect_output '^go version go1\.' goc "go version"
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg a "$SA" --arg b "$SB" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "go") | {key: .slug, value: .kind}] | from_entries
    | .[$a] == "hosted" and .[$b] == "hosted" and .[$m] == "mirror" and .[$c] == "mirror"' >/dev/null
}
mx_check "two hosted registries and two mirrors exist through the admin API" registries_listed

# ------------------------------------------------ hosted registry A: upload
build plain1 "$PLAIN" v1.0.0 "plain-a-1.0.0"
build plain2 "$PLAIN" v1.1.0 "plain-a-1.1.0"
mx_check "upload a module to hosted registry A (v1.0.0)" expect_upload 201 "$REG_A" "$PLAIN" v1.0.0 plain1
mx_check "upload a second version (v1.1.0)" expect_upload 201 "$REG_A" "$PLAIN" v1.1.0 plain2
ORIG_SHA="$(dl_sha "$URL_A" "$PLAIN" v1.0.0 zip 2>/dev/null || true)"
BUILT_SHA="$(sha256 <"$WORK/zips/plain1.zip")"
stored_is_built() { [ -n "$ORIG_SHA" ] && [ "$ORIG_SHA" = "$BUILT_SHA" ]; }
mx_check "the registry serves the exact bytes that were uploaded" stored_is_built
get() { mx_curl -f -H "Authorization: ${MX_BASIC}" "$1"; } # URL -> body
list_check() { get "${URL_A}/${PLAIN}/@v/list" | tr '\n' ' ' | grep -q '^v1.0.0 v1.1.0 $'; }
mx_check "@v/list lists both versions in order" list_check
latest_check() { get "${URL_A}/${PLAIN}/@latest" | grep -q 'v1.1.0'; }
mx_check "@latest names the highest release" latest_check
mx_check "unauthenticated @v/list answers 401" mx_status 401 "${URL_A}/${PLAIN}/@v/list"
mx_check "a module the hosted registry does not have is a 404, not a fetch from a public proxy" http 404 "${URL_A}/example.com/nothing/@v/list"
mx_check "the routes without a registry slug are not served (404)" http 404 "${MX_BASE}/go/${PLAIN}/@v/list"

proj c-a "$PLAIN"
mx_check "go get over netrc Basic from the hosted registry" getmod c-a "$PLAIN" v1.0.0
mx_check "the consumer builds and runs the uploaded code" runs c-a "plain-a-1.0.0"
proj c-basic "$PLAIN"
AUTH=basic mx_check "go get with GOAUTH supplying a Basic header" getmod c-basic "$PLAIN" v1.0.0
proj c-bearer "$PLAIN"
AUTH=bearer mx_check "go get with GOAUTH supplying a Bearer header" getmod c-bearer "$PLAIN" v1.0.0
proj c-old "$PLAIN"
IMG="$GO_OLD" mx_check "go 1.26 get over netrc Basic" getmod c-old "$PLAIN" v1.0.0
proj c-bad "$PLAIN"
KURRA_PW=wrong-password mx_check_fails "go get with a wrong netrc password is rejected (401)" '401|Unauthorized|invalid' getmod c-bad "$PLAIN" v1.0.0
mx_check_fails "go's error names the registry address /go/<slug>/" "/go/${SA}/${PLAIN}/@v/" getmod c-a "$PLAIN" v9.9.9
mx_check "go list -m -versions lists both versions" expect_output "${PLAIN} v1.0.0 v1.1.0" goc "cd c-a && go list -m -versions ${PLAIN}"
mx_check "go get @latest picks the highest release" expect_output "${PLAIN} v1.1.0" goc "cd c-a && go get ${PLAIN}@latest && go list -m ${PLAIN}"
pinned_clean() { GH="$(fresh)" goc "cd $1 && go mod download"; } # DIR
mx_check "a pinned go.mod and go.sum download on a clean module cache" pinned_clean c-basic

# hosted validators, ranges and the read-only protocol
ETAG="$(mx_header etag -H "Authorization: ${MX_BASIC}" "${URL_A}/${PLAIN}/@v/v1.0.0.info")"
mx_check "a version document carries a strong ETag" bash -c "[ -n '${ETAG}' ]"
mx_check "If-None-Match answers 304" http 304 -H "If-None-Match: ${ETAG}" "${URL_A}/${PLAIN}/@v/v1.0.0.info"
mx_check "HEAD of the zip answers 200" http 200 -I "${URL_A}/${PLAIN}/@v/v1.0.0.zip"
mx_check "a Range request on the zip answers 206" http 206 -H "Range: bytes=0-9" "${URL_A}/${PLAIN}/@v/v1.0.0.zip"
mx_check "the proxy protocol is read-only (PUT is 405)" http 405 -X PUT "${URL_A}/${PLAIN}/@v/v9.0.0.info"
mx_check "a hosted registry answers 404 to checksum database requests" http 404 "${URL_A}/sumdb/sum.golang.org/supported"

# a module depending on another hosted module, an upper-case path, a /v2 path
build app "$APP" v1.0.0 "" "$(printf 'require %s v1.0.0\n' "$PLAIN")" "" "$(printf 'package lib\n\nimport p "%s"\n\nconst Value = "app:" + p.Value\n' "$PLAIN")"
zipmod app "$APP" v1.0.0
mx_check "upload a module that requires another hosted module" expect_upload 201 "$REG_A" "$APP" v1.0.0 app
proj c-dep "$APP"
mx_check "go get resolves the dependency from the same registry" getmod c-dep "$APP" v1.0.0
mx_check "the dependent module builds against the hosted dependency" runs c-dep "app:plain-a-1.0.0"
build upper "$UPPER" v1.0.0 "upper-1.0.0"
mx_check "upload a module path with a capital letter" expect_upload 201 "$REG_A" "$UPPER" v1.0.0 upper
proj c-upper "$UPPER"
mx_check "go get fetches the capital-letter path through its escaped form" getmod c-upper "$UPPER" v1.0.0
mx_check "the capital-letter module builds" runs c-upper "upper-1.0.0"
build v2 "$V2" v2.0.0 "v2-2.0.0"
mx_check "upload a /v2 module (v2.0.0)" expect_upload 201 "$REG_A" "$V2" v2.0.0 v2
proj c-v2 "$V2"
mx_check "go get fetches the /v2 module" getmod c-v2 "$V2" v2.0.0
mx_check "the /v2 module builds" runs c-v2 "v2-2.0.0"
mx_check "a v2 version without the /v2 suffix is refused (400)" expect_upload 400 "$REG_A" "$PLAIN" v2.0.0 plain1

# -------------------------------------------------------- duplicate upload
mx_check "uploading the same version again is refused (409)" expect_upload 409 "$REG_A" "$PLAIN" v1.0.0 plain1
same_zip() { [ "$(dl_sha "$URL_A" "$PLAIN" v1.0.0 zip)" = "$ORIG_SHA" ] || { echo "zip changed after the duplicate"; return 1; }; }
mx_check "the original zip is byte-identical after the duplicate upload" same_zip
build plain1x "$PLAIN" v1.0.0 "plain-different"
mx_check "different bytes for an existing version are refused too (409)" expect_upload 409 "$REG_A" "$PLAIN" v1.0.0 plain1x
mx_check "the original zip is byte-identical after the different-bytes upload" same_zip
mx_check "the pinned consumer still builds the original code" runs c-basic "plain-a-1.0.0"
build pseudo "$PLAIN" v0.0.0-20240101000000-abcdef123456 "pseudo"
mx_check "a pseudo-version is refused without allow_pseudo (400)" expect_upload 400 "$REG_A" "$PLAIN" v0.0.0-20240101000000-abcdef123456 pseudo

# ------------------------------------------------------------- strict mode
build strict "$STRICT" v1.0.0 "strict-1.0.0"
mx_check "strict mode refuses a path no reservation covers (403)" expect_upload 403 "$REG_A" "$STRICT" v1.0.0 strict
mx_check "the refusal names strict mode and the way out" body_has 'strict mode.*reserv'
add_strict_reservation() {
  [ "$(reserve "$REG_A" "example.com/mxz${RUNID}/strict")" = 201 ] || { echo "reservation not created"; return 1; }
  expect_upload 201 "$REG_A" "$STRICT" v1.0.0 strict
}
mx_check "after reserving the path, the strict-mode upload succeeds" add_strict_reservation
build pub "$PUBN" v1.0.0 "pub-1.0.0"
mx_check "a mirror's upstream serving a path makes the upload refused (409, already public)" expect_upload 409 "$REG_B" "$PUBN" v1.0.0 pub
mx_check "the refusal names the mirror and the override" body_has 'already public.*shadow_public_override'

# --------------------------------------------------- retract and deprecate
build retr1 "$RETR" v1.0.0 "retr-1.0.0"
build retr2 "$RETR" v1.1.0 "retr-1.1.0"
build retr3 "$RETR" v1.2.0 "retr-1.2.0" "$(printf 'retract v1.1.0 // matrix retraction\n')"
mx_check "upload v1.0.0 of the retraction module" expect_upload 201 "$REG_A" "$RETR" v1.0.0 retr1
mx_check "upload v1.1.0 (to be retracted)" expect_upload 201 "$REG_A" "$RETR" v1.1.0 retr2
mx_check "upload v1.2.0, whose go.mod retracts v1.1.0" expect_upload 201 "$REG_A" "$RETR" v1.2.0 retr3
retracted_served() {
  mx_curl -f -H "Authorization: ${MX_BASIC}" "${URL_A}/${RETR}/@v/list" | grep -q '^v1.1.0$' \
    && http 200 "${URL_A}/${RETR}/@v/v1.1.0.zip" && http 200 "${URL_A}/${RETR}/@v/v1.1.0.mod"
}
mx_check "the retracted version stays in @v/list and its files are still served" retracted_served
proj c-retr "$RETR"
list_hides() {
  local out
  out="$(goc "cd c-retr && go list -m -versions ${RETR}")" || return 1
  printf '%s' "$out" | grep -q "v1.0.0 v1.2.0" && ! printf '%s' "$out" | grep -q "v1.1.0" || { echo "$out"; return 1; }
}
mx_check "go list -m -versions hides the retracted version" list_hides
mx_check "go list -m -versions -retracted shows it" expect_output "v1.0.0 v1.1.0 v1.2.0" goc "cd c-retr && go list -m -versions -retracted ${RETR}"
mx_check "go get @latest does not choose the retracted version" expect_output "${RETR} v1.2.0" goc "cd c-retr && go get ${RETR}@latest && go list -m ${RETR}"
proj c-retr-pin "$RETR"
mx_check "a pin on the retracted version still downloads (with go's warning)" expect_output 'retracted' goc "cd c-retr-pin && go get ${RETR}@v1.1.0"
build depr "$DEPR" v1.0.0 "depr-1.0.0" "" "$(printf '// Deprecated: use something else.\n')"
mx_check "upload a module whose go.mod carries a Deprecated comment" expect_upload 201 "$REG_A" "$DEPR" v1.0.0 depr
proj c-depr "$DEPR"
mx_check "go get the deprecated module" getmod c-depr "$DEPR" v1.0.0
mx_check "go reads the deprecation from the served go.mod" expect_output 'use something else' goc "cd c-depr && go list -m -u -f '{{.Deprecated}}' ${DEPR}"

# ------------------------------------------------------- remove / restore
build rm1 "$YK" v1.0.0 "rm-1.0.0"
build rm2 "$YK" v1.1.0 "rm-1.1.0"
mx_check "upload the module used for removal (v1.0.0)" expect_upload 201 "$REG_A" "$YK" v1.0.0 rm1
mx_check "upload the module used for removal (v1.1.0)" expect_upload 201 "$REG_A" "$YK" v1.1.0 rm2
proj c-rm "$YK"
mx_check "go get a project pinned to the version that will be removed" getmod c-rm "$YK" v1.0.0
remove_rm() { [ "$(modop remove "$YK" v1.0.0)" = 200 ]; }
mx_check "admin removal of the version answers 200" remove_rm
mx_check "the removed version's zip is a 404" http 404 "${URL_A}/${YK}/@v/v1.0.0.zip"
removed_gone() {
  local list
  list="$(mx_curl -f -H "Authorization: ${MX_BASIC}" "${URL_A}/${YK}/@v/list")"
  [ "$list" = "v1.1.0" ] || { echo "list: $list"; return 1; }
}
mx_check "the removed version is out of @v/list" removed_gone
rm_pinned() { GH="$(fresh)" goc "cd c-rm && go mod download"; }
mx_check_fails "a pinned download of the removed version fails on a clean module cache" "404|not found|reading .*/go/${SA}/" rm_pinned
mx_check "uploading the removed version again is refused (409)" expect_upload 409 "$REG_A" "$YK" v1.0.0 rm1
restore_rm() { [ "$(modop restore "$YK" v1.0.0)" = 200 ]; }
mx_check "the admin restore route restores the version" restore_rm
mx_check "after the restore the pinned download works on a clean module cache" rm_pinned
restored_listed() { get "${URL_A}/${YK}/@v/list" | grep -q '^v1.0.0$'; }
mx_check "the restored version is back in @v/list" restored_listed
build pg1 "$PG" v1.0.0 "purged-1.0.0"
mx_check "upload the module used for purge" expect_upload 201 "$REG_A" "$PG" v1.0.0 pg1
purge_flow() {
  [ "$(modop remove "$PG" v1.0.0)" = 200 ] || { echo "remove failed"; return 1; }
  [ "$(modop purge "$PG" v1.0.0)" = 200 ] || { echo "purge failed"; return 1; }
  [ "$(modop restore "$PG" v1.0.0)" = 409 ] || { echo "a purged version restored"; return 1; }
}
mx_check "a purged version cannot be restored (409)" purge_flow
mx_check "a purged version cannot be uploaded again (409)" expect_upload 409 "$REG_A" "$PG" v1.0.0 pg1

# ------------------------------------------------- independent hosted paths
build plainb "$PLAIN" v1.0.0 "plain-b-1.0.0"
mx_check "upload the same module path and version to hosted registry B" expect_upload 201 "$REG_B" "$PLAIN" v1.0.0 plainb
proj c-b "$PLAIN"
GP="$URL_B" mx_check "go get from registry B" getmod c-b "$PLAIN" v1.0.0
mx_check "registry B serves its own bytes" runs c-b "plain-b-1.0.0"
independent() {
  [ "$(dl_sha "$URL_B" "$PLAIN" v1.0.0 zip)" != "$ORIG_SHA" ] && [ "$(dl_sha "$URL_A" "$PLAIN" v1.0.0 zip)" = "$ORIG_SHA" ]
}
mx_check "the same path in two hosted registries is two independent modules" independent
list_b() { [ "$(mx_curl -f -H "Authorization: ${MX_BASIC}" "${URL_B}/${PLAIN}/@v/list")" = "v1.0.0" ]; }
mx_check "registry B lists only its own version" list_b

# ------------------------------------------------------------------- mirror
proj c-mn "$UPN"
proj c-mc "$UPC"
mirror_install_n() { GP="$URL_M" getmod c-mn "$UPN" v1.0.0 && GP="$URL_M" runs c-mn upstream; }
mirror_install_c() { GP="$URL_C" getmod c-mc "$UPC" v1.0.0 && GP="$URL_C" runs c-mc upstream; }
mx_check "go get through the mirror without a credential" mirror_install_n
mx_check "go get through the mirror with an upstream credential" mirror_install_c
no_auth_seen() { ! fake_requests | jq -r '.[]' | grep -F "${UPN}" | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the upstream no Authorization header" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -qF "GET /${UPC}/@v/list auth=yes" || { echo "the list request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -qF "GET /${UPC}/@v/v1.0.0.zip auth=yes" || { echo "the zip request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to its upstream" credential_seen
if [ -n "$GATEWAY_IP" ]; then
  second_host() {
    local reqs
    reqs="$(fake_requests | jq -r '.[]')"
    printf '%s\n' "$reqs" | grep -qF "files GET /${UPC}/@v/v1.0.0.zip auth=no" || { echo "no zip fetch on the second host:"; printf '%s\n' "$reqs"; return 1; }
    ! printf '%s\n' "$reqs" | grep -F 'files ' | grep -q 'auth=yes'
  }
  mx_check "the credential never reached the host the zip was redirected to" second_host
else
  mx_skip "the credential never reached the host the zip was redirected to" "gateway address not found"
fi
only_upstream_gets_it() { ! fake_requests | jq -r '.[]' | grep -q "${MX_TOKEN}"; }
mx_check "the client's own token never reaches the upstream" only_upstream_gets_it
mirror_upload_refused() { expect_upload 409 "$REG_M" "$PLAIN" v1.0.0 plain1; }
mx_check "the mirror refuses an upload (409)" mirror_upload_refused
fall_through() { proj c-ft "$UPN"; GP="${URL_A},${URL_M}" getmod c-ft "$UPN" v1.0.0 && GP="${URL_A},${URL_M}" runs c-ft upstream; }
mx_check "GOPROXY=<hosted>,<mirror> falls through to the mirror on the hosted 404" fall_through
mx_check "a mirror answers 404 for a module its upstream lacks, so go would move on" http 404 "${URL_M}/example.com/nothing/@v/list"

# ------------------------------------------------------- ever-hosted deny
proj c-sh-pre "$SHADOW"
cache_shadow() { GP="$URL_M" getmod c-sh-pre "$SHADOW" v1.0.0 && GP="$URL_M" runs c-sh-pre upstream; }
mx_check "the mirror serves, and caches, a public path before a hosted registry uploads it" cache_shadow
build shadow "$SHADOW" v1.0.0 "shadow-hosted"
mx_check "upload that path to hosted registry B (override recorded)" expect_upload 201 "$REG_B" "$SHADOW" v1.0.0 shadow
shadow_denied() {
  local base ext
  for base in "$URL_M" "$URL_C" "$URL_SEED"; do
    http 403 "${base}/${SHADOW}/@v/list" || return 1
    http 403 "${base}/${SHADOW}/@latest" || return 1
    for ext in info mod zip; do
      http 403 "${base}/${SHADOW}/@v/v1.0.0.${ext}" || return 1
    done
  done
}
mx_check "every mirror answers 403 for a path a hosted registry uploaded: list, latest and the cached files" shadow_denied
proj c-sh-post "$SHADOW"
GP="$URL_M" GH="$(fresh)" mx_check_fails "go get through the mirror alone fails with 403" '403|reserved' getmod c-sh-post "$SHADOW" v1.0.0
GP="${URL_M},${URL_B}" GH="$(fresh)" mx_check_fails "GOPROXY=<mirror>,<hosted> does not fall through on a 403" '403|reserved' getmod c-sh-post "$SHADOW" v1.0.0
hosted_first() { proj c-sh-b "$SHADOW"; GP="${URL_B},${URL_M}" getmod c-sh-b "$SHADOW" v1.0.0 && GP="${URL_B},${URL_M}" runs c-sh-b shadow-hosted; }
mx_check "GOPROXY=<hosted>,<mirror> reads the module from the hosted registry" hosted_first
release_path() {
  [ "$(admin DELETE "${T}/ever-hosted?ecosystem=go&name=${SHADOW}&confirm=true")" = 204 ] || { echo "release failed"; return 1; }
  http 200 "${URL_M}/${SHADOW}/@v/list"
}
mx_check "releasing the path lets the mirror serve the public module again" release_path

# --------------------------------------------------------------- oversize
big_upload() {
  mkmod big "$BIG" v1.0.0 "big-1.0.0"
  cp "$WORK/big.bin" "$WORK/src/big/${BIG}@v1.0.0/blob.bin"
  zipmod big "$BIG" v1.0.0
  expect_upload 413 "$REG_A" "$BIG" v1.0.0 big
}
mx_check "an upload of a ~2 MiB zip is rejected with 413 (the stack sets 1 MiB)" big_upload
mx_check "the rejected oversize module was not stored (404)" http 404 "${URL_A}/${BIG}/@v/list"

# ================================================================ delivery mode
# Hosted registry A (PLAIN v1.0.0; c-basic holds its go.sum) and the mirror
# (UPN v1.0.0; c-mn holds its go.sum, both cached above). go downloads into
# an empty module cache and checks the zip against go.sum.
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="${URL_A}/${PLAIN}/@v/v1.0.0.zip"
DLV_MIRROR_URL="${URL_M}/${UPN}/@v/v1.0.0.zip"
DLV_UPSTREAM_SHA="$(curl -sfL "http://localhost:${FILES_PORT}/${UPN}/@v/v1.0.0.zip" | sha256)"
dl_known() { [ -n "$ORIG_SHA" ] && [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the reference hashes are known" dl_known
dl_go() { # IMAGE GOPROXY DIR
  local cache
  cache="$(fresh)"
  IMG="$1" GP="$2" GH="$cache" goc "cd $3 && go mod download" || return 1
  find "$WORK/gopath/${cache}/pkg/mod/cache/download" -name '*.zip' 2>/dev/null | grep -q . || { echo "no zip was downloaded"; return 1; }
}
for dlv_img in "$GO_IMG" "$GO_OLD"; do
  mx_check "delivery proxy: ${dlv_img} downloads a hosted module zip, storage untouched" mx_dlv_proxy "$REG_A" dl_go "$dlv_img" "$URL_A" c-basic
  mx_check "delivery proxy: ${dlv_img} downloads through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_go "$dlv_img" "$URL_M" c-mn
done
mx_check "delivery redirect: the hosted zip answers 307 to storage" mx_dlv_307 "$REG_A" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's zip answers 307 to storage" mx_dlv_307 "$REG_M" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "${URL_A}/${PLAIN}/@v/v1.0.0.info" && http 200 "${URL_A}/${PLAIN}/@v/v1.0.0.mod" &&
    http 200 "${URL_A}/${PLAIN}/@v/list" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: .info, .mod and the list stream (200) and an unauthenticated zip GET is 401" dl_streams
mx_check "delivery redirect: the hosted zip's bytes through the redirect are what was uploaded" mx_dlv_bytes "$ORIG_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's zip bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -H "Authorization: ${MX_BASIC}" "$DLV_MIRROR_URL"
for dlv_img in "$GO_IMG" "$GO_OLD"; do
  mx_check "delivery redirect: ${dlv_img} downloads a hosted module zip from storage (go.sum verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_go "$dlv_img" "$URL_A" c-basic
  mx_check "delivery redirect: ${dlv_img} downloads through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_go "$dlv_img" "$URL_M" c-mn
done
mx_check "delivery redirect: go refuses a redirect from https kurra to http storage" \
  mx_dlv_downgrade 'redirected from secure URL .* to insecure URL' "$REG_A" dl_go "$GO_IMG" "$URL_A" c-basic

# ================================================================ blocked versions
# A manual block keeps the version out of the listings (@v/list, @latest) and
# refuses its download with 451. Hosted: PLAIN v1.1.0 of registry A. Mirror:
# UPN v1.0.0, the only version its upstream serves.
BLK_AUTH=(-H "Authorization: ${MX_BASIC}")
latest_of() { # DIR: the version `go get MODULE@latest` resolves in a clean cache
  GH="$(fresh)" goc "cd $1 && go get ${PLAIN}@latest && go list -m -f '{{.Version}}' ${PLAIN}" | tail -n 1
}
latest_is() { [ "$(latest_of "$1")" = "$2" ] || { echo "resolved '$(latest_of "$1")', expected $2"; return 1; }; } # DIR VERSION
proj c-blk "$PLAIN"
is() { [ "$1" = "$2" ] || { echo "got '$1', expected '$2'"; return 1; }; } # GOT WANT
# The block is set in this shell, so its cleanup is registered here too.
mx_on_exit "mx_unblock go true '${PLAIN}' v1.1.0"
mx_on_exit "mx_unblock go false '${UPN}' v1.0.0"
mx_check "blocked hosted: the block on v1.1.0 is set (201)" is "$(mx_block go true "$PLAIN" v1.1.0)" 201
blk_list_lacks() { local l; l="$(mx_curl -f "${BLK_AUTH[@]}" "$1")"; ! printf '%s\n' "$l" | grep -qx "$2" || { echo "listing still names $2"; return 1; }; } # URL VERSION
list_has() { get "$1" | grep -qx "$2"; } # URL VERSION
mx_check "blocked hosted: @v/list leaves v1.1.0 out" blk_list_lacks "${URL_A}/${PLAIN}/@v/list" v1.1.0
mx_check "blocked hosted: @v/list still lists v1.0.0" list_has "${URL_A}/${PLAIN}/@v/list" v1.0.0
latest_doc() { get "${URL_A}/${PLAIN}/@latest" | grep -q 'v1.0.0' && ! get "${URL_A}/${PLAIN}/@latest" | grep -q 'v1.1.0'; }
mx_check "blocked hosted: @latest answers v1.0.0, the newest unblocked version" latest_doc
mx_check "blocked hosted: go get @latest resolves v1.0.0" latest_is c-blk v1.0.0
mx_check "blocked hosted: go list -m -versions leaves v1.1.0 out" expect_output "^${PLAIN} v1.0.0\$" goc "cd c-blk && go list -m -versions ${PLAIN}"
blk_pin() { GH="$(fresh)" goc "cd c-blk && go get ${PLAIN}@v1.1.0"; }
mx_check_fails "blocked hosted: an exact pin on v1.1.0 fails" '451|not found|unavailable|reading .*/go/'"${SA}"'/' blk_pin
mx_check "blocked hosted: the v1.1.0 zip answers 451" http 451 "${URL_A}/${PLAIN}/@v/v1.1.0.zip"
blk_reason() { mx_curl "${BLK_AUTH[@]}" "${URL_A}/${PLAIN}/@v/v1.1.0.zip" | grep -qF "$MX_BLOCK_REASON"; }
mx_check "blocked hosted: the 451 body carries the reason" blk_reason
mx_check "blocked hosted: unblocking answers 204" is "$(mx_unblock go true "$PLAIN" v1.1.0)" 204
mx_check "blocked hosted: after the unblock go get @latest resolves v1.1.0 again" latest_is c-blk v1.1.0

mx_check "blocked mirror: the block on the upstream's v1.0.0 is set (201)" is "$(mx_block go false "$UPN" v1.0.0)" 201
blk_mirror_list() { local l; l="$(mx_curl -f "${BLK_AUTH[@]}" "${URL_M}/${UPN}/@v/list")"; ! printf '%s\n' "$l" | grep -qx v1.0.0; }
mx_check "blocked mirror: @v/list leaves v1.0.0 out" blk_mirror_list
mx_check "blocked mirror: @latest naming the blocked version is a 404" http 404 "${URL_M}/${UPN}/@latest"
proj c-blk-m "$UPN"
blk_mirror_latest() { GP="$URL_M" GH="$(fresh)" goc "cd c-blk-m && go get ${UPN}@latest"; }
mx_check_fails "blocked mirror: go get @latest finds nothing to resolve" '404|not found|no matching versions|unrecognized import' blk_mirror_latest
blk_mirror_pin() { GP="$URL_M" GH="$(fresh)" goc "cd c-blk-m && go get ${UPN}@v1.0.0"; }
mx_check_fails "blocked mirror: an exact pin on v1.0.0 fails" '451|not found|unavailable|reading .*/go/'"${SM}"'/' blk_mirror_pin
mx_check "blocked mirror: the zip answers 451" http 451 "${URL_M}/${UPN}/@v/v1.0.0.zip"
mx_check "blocked mirror: unblocking answers 204" is "$(mx_unblock go false "$UPN" v1.0.0)" 204
blk_mirror_back() { GP="$URL_M" GH="$(fresh)" goc "cd c-blk-m && go get ${UPN}@latest && go list -m -f '{{.Version}}' ${UPN}" | tail -n 1 | grep -qx v1.0.0; }
mx_check "blocked mirror: after the unblock go get @latest resolves v1.0.0 again" blk_mirror_back

mx_finish
