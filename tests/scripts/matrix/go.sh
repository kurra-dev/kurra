#!/usr/bin/env bash
# Real `go` against kurra's Go proxy (UP-GO-03, UP-GO-01):
#   - credentials work as Basic via ~/.netrc and via GOAUTH (a command that
#     prints Basic or Bearer headers); a wrong password is rejected
#   - with GOPROXY=<kurra>,<other> a module kurra's upstream does not have
#     is relayed as 404/410, so go moves on to the next proxy instead of
#     stopping on a 502
# The module the credentialed checks fetch is a tiny one uploaded to the
# tenant's hosted Go storage (no upstream traffic). The fall-through check
# asks kurra's upstream (proxy.golang.org) about one nonexistent module
# path and is SKIPPED if that upstream is unreachable.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

GO_IMG="golang:latest"
mx_pull "$GO_IMG"
mx_init

MOD="kurra.matrix/r${MX_RUN//[^0-9]/}/hosted"
VER="v1.0.0"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"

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
    -F "zip=@${WORK}/module.zip" "/api/v1/tenants/${MX_TENANT_ID}/go-modules")"
  [ "$code" = 201 ] || { echo "upload answered ${code}"; return 1; }
}
mx_check "setup: upload a hosted Go module to the tenant" upload

mx_check "kurra: unauthenticated @v/list answers 401" mx_status 401 "${MX_BASE}/go/${MOD}/@v/list"
mx_check "kurra: Basic auth is accepted on the Go proxy (200)" \
  mx_status 200 -H "Authorization: ${MX_BASIC}" "${MX_BASE}/go/${MOD}/@v/list"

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
mx_check "go: Basic credentials from ~/.netrc fetch the module (UP-GO-03)" \
  goget "${NETRC} && GOPROXY=${MX_BASE}/go go get ${MOD}@${VER}"

# GOAUTH command (files/goauth.sh): go sends the header it prints.
AUTH_HEADER="Authorization: ${MX_BASIC}" mx_check "go: GOAUTH command supplying a Basic header fetches the module" \
  goget "GOAUTH='sh /goauth.sh' GOPROXY=${MX_BASE}/go go get ${MOD}@${VER}"
AUTH_HEADER="Authorization: Bearer ${MX_TOKEN}" mx_check "go: GOAUTH command supplying a Bearer header fetches the module" \
  goget "GOAUTH='sh /goauth.sh' GOPROXY=${MX_BASE}/go go get ${MOD}@${VER}"

KURRA_PW="wrong-password" mx_check_fails "go: a wrong netrc password is rejected (401)" '401|Unauthorized|invalid' \
  goget "${NETRC} && GOPROXY=${MX_BASE}/go go get ${MOD}@${VER}"

# GOPROXY=a,b only moves on after a 404/410 from a.
GOLANG_PROXY="https://proxy.golang.org/kurra.invalid/zz/@v/list"
absent_status() {
  local s
  s="$(mx_curl -o /dev/null -w '%{http_code}' -H "Authorization: ${MX_BASIC}" "${MX_BASE}/go/kurra.invalid/zz/@v/list")"
  case "$s" in 404 | 410) return 0 ;; *) echo "expected 404/410, got ${s}"; return 1 ;; esac
}
upstream_absent() {
  case "$(curl -s -o /dev/null -w '%{http_code}' --max-time 20 "$GOLANG_PROXY")" in 404 | 410) return 0 ;; *) return 1 ;; esac
}
if upstream_absent; then
  mx_check "kurra: a module absent upstream is relayed as 404/410, not 502" absent_status
  mx_check "go: GOPROXY=<kurra>,<file proxy> falls through to the second proxy (UP-GO-01)" \
    goget "${NETRC} && GOPROXY=${MX_BASE}/go,file:///work/proxy go get kurra.invalid/zz@v1.0.0"
else
  mx_skip "kurra: a module absent upstream is relayed as 404/410, not 502" "proxy.golang.org not reachable"
  mx_skip "go: GOPROXY=<kurra>,<file proxy> falls through to the second proxy" "proxy.golang.org not reachable"
fi

mx_finish
