#!/usr/bin/env bash
# Real `go` against kurra's Go registries (/go/<slug>/):
#   - credentials work as Basic via ~/.netrc and via GOAUTH (a command that
#     prints Basic or Bearer headers); a wrong password is rejected
#   - a hosted registry serves the module uploaded to it; a module or version
#     it does not have is a 404, so with GOPROXY=<hosted>,<other> go moves on
#     to the next proxy, and the routes without a registry slug are gone
#   - the seeded mirror of the public proxy (go-proxy) relays a module its
#     upstream does not have as 404/410, so go also moves on instead of
#     stopping on a 502
# The module the credentialed checks fetch is a tiny one uploaded to a hosted
# Go registry the script creates (no upstream traffic) and removes at exit.
# The mirror check asks kurra's upstream (proxy.golang.org) about one
# nonexistent module path and is SKIPPED if that upstream is unreachable.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

GO_IMG="golang:latest"
mx_pull "$GO_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
MOD="kurra.matrix/r${RUNID}/hosted"
VER="v1.0.0"
SLUG="mx-go-${RUNID}"
T="/api/v1/tenants/${MX_TENANT_ID}"
HOSTED="${MX_BASE}/go/${SLUG}"
MIRROR="${MX_BASE}/go/go-proxy"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"

REG_ID="$(mx_api -X POST -d "{\"ecosystem\":\"go\",\"kind\":\"hosted\",\"slug\":\"${SLUG}\"}" "${T}/registries" | jq -r '.id // empty')"
[ -n "$REG_ID" ] || { echo "setup failed: could not create the hosted Go registry" >&2; exit 2; }
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${REG_ID}"

# Hosted module zip and a local file proxy holding kurra.invalid/zz.
mkdir -p "$WORK/hosted/${MOD}@${VER}" "$WORK/zz/kurra.invalid/zz@v1.0.0" "$WORK/proxy/kurra.invalid/zz/@v"
printf 'module %s\n\ngo 1.21\n' "$MOD" >"$WORK/hosted/${MOD}@${VER}/go.mod"
printf 'package hosted\n' >"$WORK/hosted/${MOD}@${VER}/hosted.go"
(cd "$WORK/hosted" && zip -qrD ../module.zip "${MOD}@${VER}")
printf 'module kurra.invalid/zz\n\ngo 1.21\n' >"$WORK/zz/kurra.invalid/zz@v1.0.0/go.mod"
printf 'package zz\n' >"$WORK/zz/kurra.invalid/zz@v1.0.0/zz.go"
(cd "$WORK/zz" && zip -qrD "../proxy/kurra.invalid/zz/@v/v1.0.0.zip" kurra.invalid/zz@v1.0.0)
printf 'module kurra.invalid/zz\n\ngo 1.21\n' >"$WORK/proxy/kurra.invalid/zz/@v/v1.0.0.mod"
printf '{"Version":"v1.0.0","Time":"2024-01-01T00:00:00Z"}' >"$WORK/proxy/kurra.invalid/zz/@v/v1.0.0.info"
printf 'v1.0.0\n' >"$WORK/proxy/kurra.invalid/zz/@v/list"

upload() {
  local code
  code="$(mx_api_form -o /dev/null -w '%{http_code}' -X POST -F "module=${MOD}" -F "version=${VER}" \
    -F "zip=@${WORK}/module.zip" "${T}/registries/${REG_ID}/go-modules")"
  [ "$code" = 201 ] || { echo "upload answered ${code}"; return 1; }
}
mx_check "setup: upload a Go module to the hosted registry" upload

reupload_conflict() {
  local code
  code="$(mx_api_form -o /dev/null -w '%{http_code}' -X POST -F "module=${MOD}" -F "version=${VER}" \
    -F "zip=@${WORK}/module.zip" "${T}/registries/${REG_ID}/go-modules")"
  [ "$code" = 409 ] || { echo "re-upload answered ${code}"; return 1; }
}
mx_check "kurra: uploading the same version again is refused (409)" reupload_conflict

mx_check "kurra: unauthenticated @v/list answers 401" mx_status 401 "${HOSTED}/${MOD}/@v/list"
mx_check "kurra: Basic auth is accepted on the Go proxy (200)" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${HOSTED}/${MOD}/@v/list"
mx_check "kurra: a module the hosted registry does not have is a 404, not a fetch from the public proxy" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${HOSTED}/github.com/pkg/errors/@v/list"
mx_check "kurra: the routes without a registry slug are gone (404)" \
  mx_status 404 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/go/${MOD}/@v/list"

# goget NAME-ENV... : run `go get` of the hosted module in a fresh module
# with the given extra shell setup (netrc/GOAUTH) already applied.
goget() {
  MX_ARGS=(-v "${WORK}:/work:ro" -v "${MX_ROOT}/tests/scripts/matrix/files/goauth.sh:/goauth.sh:ro" \
    -e "KURRA_PASSWORD=${KURRA_PW:-$MX_TOKEN}" -e "KURRA_AUTH_HEADER=${AUTH_HEADER:-}" -e GOTOOLCHAIN=local \
    -e GOFLAGS=-mod=mod -e "GONOSUMDB=kurra.matrix,kurra.invalid" -e GOPATH=/tmp/gopath -e HOME=/tmp/home)
  mx_client go "$GO_IMG" bash -c "mkdir -p /tmp/home /app && cd /app && go mod init app >/dev/null 2>&1 && $1"
}

# go matches the netrc machine against host:port.
NETRC='printf "machine localhost:8080 login x password %s\n" "$KURRA_PASSWORD" > $HOME/.netrc && chmod 600 $HOME/.netrc'
mx_check "go: Basic credentials from ~/.netrc fetch the module" \
  goget "${NETRC} && GOPROXY=${HOSTED} go get ${MOD}@${VER}"

# GOAUTH command (files/goauth.sh): go sends the header it prints.
AUTH_HEADER="Authorization: ${MX_BASIC}" mx_check "go: GOAUTH command supplying a Basic header fetches the module" \
  goget "GOAUTH='sh /goauth.sh' GOPROXY=${HOSTED} go get ${MOD}@${VER}"
AUTH_HEADER="Authorization: Bearer ${MX_TOKEN}" mx_check "go: GOAUTH command supplying a Bearer header fetches the module" \
  goget "GOAUTH='sh /goauth.sh' GOPROXY=${HOSTED} go get ${MOD}@${VER}"

KURRA_PW="wrong-password" mx_check_fails "go: a wrong netrc password is rejected (401)" '401|Unauthorized|invalid' \
  goget "${NETRC} && GOPROXY=${HOSTED} go get ${MOD}@${VER}"

# GOPROXY=a,b only moves on after a 404/410 from a. The hosted registry
# answers 404 for a module it does not have, so this needs no upstream.
mx_check "go: GOPROXY=<hosted>,<file proxy> falls through to the second proxy on the hosted 404" \
  goget "${NETRC} && GOPROXY=${HOSTED},file:///work/proxy go get kurra.invalid/zz@v1.0.0"

# The seeded mirror relays what its upstream says.
GOLANG_PROXY="https://proxy.golang.org/kurra.invalid/zz/@v/list"
absent_status() {
  local s
  s="$(mx_curl -o /dev/null -w '%{http_code}' -H "Authorization: ${MX_BASIC}" "${MIRROR}/kurra.invalid/zz/@v/list")"
  case "$s" in 404 | 410) return 0 ;; *) echo "expected 404/410, got ${s}"; return 1 ;; esac
}
upstream_absent() {
  case "$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "$GOLANG_PROXY")" in 404 | 410) return 0 ;; *) return 1 ;; esac
}
if upstream_absent; then
  mx_check "kurra: the go-proxy mirror relays a module absent upstream as 404/410, not 502" absent_status
  mx_check "go: GOPROXY=<mirror>,<file proxy> falls through to the second proxy" \
    goget "${NETRC} && GOPROXY=${MIRROR},file:///work/proxy go get kurra.invalid/zz@v1.0.0"
else
  mx_skip "kurra: the go-proxy mirror relays a module absent upstream as 404/410, not 502" "proxy.golang.org not reachable"
  mx_skip "go: GOPROXY=<mirror>,<file proxy> falls through to the second proxy" "proxy.golang.org not reachable"
fi

mx_finish
