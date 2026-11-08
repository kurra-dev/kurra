#!/usr/bin/env bash
# NuGet against hosted and mirror registries, with the real dotnet 8 client
# (restore, push, delete, list package, package search) in the SDK image. Each
# run creates two hosted registries and two mirrors of a throwaway fake v3
# feed (its registration and search resources sit on a SECOND port, like
# nuget.org's separate hosts; kurra never reaches nuget.org: the seeded
# `nuget-org` mirror is pointed at the fake for the run) and removes them at
# exit. Every dotnet run is a fresh container with its own HOME, packages
# folder and HTTP cache, never the host's.
#   hosted: 401 Basic challenge, Basic and X-NuGet-ApiKey, no
#     RepositorySignatures, `dotnet nuget push -k`, restore with Basic
#     credentials, every client-visible URL and the restored package's
#     recorded source under /nuget/<slug>/, a lock file whose content hash is
#     the pushed package's, HEAD/Range/304; a duplicate is 409 (and
#     --skip-duplicate succeeds) with the original bytes unchanged, whatever
#     the version spelling; strict mode refuses an unreserved id (403, also
#     with --skip-duplicate) until it is reserved; `dotnet nuget delete`
#     unlists (still restorable, hidden from search and registration) and a
#     POST relists; the deprecation admin route shows in `dotnet list package
#     --deprecated`; admin removal makes a pinned restore fail, a removed
#     version cannot be pushed again, and restore brings it back; the same id
#     in two hosted registries is independent
#   mirror: restore with and without an upstream credential (the fake records
#     whether it saw Authorization: only its index host does, never the second
#     host), registration and search rewritten under the registry's prefix,
#     the guardrail refusing a public id until an override is recorded, and
#     the 404 for an id a hosted registry published (version list, package,
#     nuspec, registration, search; also for a copy cached before) with a
#     hosted and a mirror source together
#   limits: an oversize push is 413
#   delivery mode: dotnet restores a hosted nupkg and a mirrored one without
#     touching storage in proxy mode; in redirect mode the flat-container
#     .nupkg answers 307 to a presigned URL (nuspec, registration and
#     version list stream), dotnet follows it with no Authorization and the
#     restored package is byte-identical to what was pushed or served upstream
# Hosted versions stay on the stack, so each run uses uniquely named ids; the
# isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

DN_IMG="mcr.microsoft.com/dotnet/sdk:8.0"
PY_IMG="python:3.11-slim"
mx_pull "$DN_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
# The SDK runs as the host user so the files it writes stay the host's, and
# NuGet's named mutex needs that user to have a passwd entry.
printf 'root:x:0:0:root:/root:/bin/bash\nmx:x:%s:%s:matrix:/tmp/home:/bin/bash\n' "$(id -u)" "$(id -g)" >"${WORK}/passwd"
T="/api/v1/tenants/${MX_TENANT_ID}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-nuget-a-${RUNID}"
SB="mx-nuget-b-${RUNID}"
SM="mx-nuget-m-${RUNID}"
SC="mx-nuget-c-${RUNID}"
URL_A="${MX_BASE}/nuget/${SA}"
URL_B="${MX_BASE}/nuget/${SB}"
URL_M="${MX_BASE}/nuget/${SM}"
URL_C="${MX_BASE}/nuget/${SC}"
PREFIX="KurraMx${RUNID}"
LIB="${PREFIX}.Lib"
DUP="${PREFIX}.Dup"
UNL="${PREFIX}.Unl"
DEP="${PREFIX}.Dep"
RMV="${PREFIX}.Rm"
BIG="${PREFIX}.Big"
STRICT="MxStrict${RUNID}.Pkg"
UP="MxUp${RUNID}.Lib"
SHADOW="MxShadow${RUNID}.Pkg"
lc() { printf '%s' "$1" | tr 'A-Z' 'a-z'; }
SEEDED=nuget-org

# Fake upstream: an index port and a second port, both reached by kurra
# through the host gateway (allowlisted by stack.sh).
FAKE_CT="kurra-matrix-fakenuget-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-nuget-feed.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "$UP" "$SHADOW" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
OTHER_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake feed did not start"
curl -sf -o /dev/null -X PUT -d "{\"index\":\"http://host.docker.internal:${FAKE_PORT}\",\"other\":\"http://host.docker.internal:${OTHER_PORT}\"}" \
  "http://localhost:${FAKE_PORT}/__hosts" || fail_setup "could not configure the fake feed"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests" | jq -r '.[]'; }
UPSTREAM_M="http://host.docker.internal:${FAKE_PORT}/m/v3/index.json"
UPSTREAM_C="http://host.docker.internal:${FAKE_PORT}/c/v3/index.json"

# The seeded mirror points at nuget.org, which the public-id guardrail would
# probe on every first push: point it at the fake for the run.
SEED_ID="$(mx_api "${T}/registries" | jq -r --arg s "$SEEDED" '.data[] | select(.ecosystem=="nuget" and .slug==$s) | .id')"
[ -n "$SEED_ID" ] || fail_setup "no seeded nuget mirror"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d "{\"upstream_url\":\"${UPSTREAM_M}\"}" "${T}/registries/${SEED_ID}")" = 200 ] \
  || fail_setup "could not repoint the seeded nuget mirror"
mx_on_exit "mx_api -o /dev/null -X PATCH -d '{\"upstream_url\":\"https://api.nuget.org/v3/index.json\"}' ${T}/registries/${SEED_ID}"

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
CRED="$(mx_api -X POST -d "{\"name\":\"mx-nuget-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"mxuser\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_C}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
REG_A="$(create_registry "{\"ecosystem\":\"nuget\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"nuget\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"nuget\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_M}\"}")"
create_registry "{\"ecosystem\":\"nuget\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_C}\",\"upstream_credential_id\":\"${CRED}\"}" >/dev/null

reserve() { # REGISTRY PREFIX -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$PREFIX")" = 201 ] || fail_setup "reserve ${PREFIX}"
# Registry B publishes ids registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"

# ----------------------------------------------------------------- helpers
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
sha512b64() { openssl dgst -sha512 -binary | base64 | tr -d '\n'; }
admin() { # METHOD PATH [BODY] -> HTTP status
  local body=()
  [ -z "${3:-}" ] || body=(-d "$3")
  mx_api -o /dev/null -w '%{http_code}' -X "$1" "${body[@]+"${body[@]}"}" "$2"
}
http() { # EXPECTED CURL_ARGS...: assert the status, Basic password = admin token
  local want="$1"
  shift
  mx_status "$want" -u "x:${MX_TOKEN}" "$@"
}
get() { mx_curl -f -u "x:${MX_TOKEN}" "$@"; }
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
flat() { printf '%s/v3-flatcontainer/%s' "$1" "$(lc "$2")"; }                # BASE ID
nupkg_url() { printf '%s/%s/%s.%s.nupkg' "$(flat "$1" "$2")" "$3" "$(lc "$2")" "$3"; } # BASE ID VER
versions() { get "$(flat "$1" "$2")/index.json" | jq -c '.versions'; }       # BASE ID
admin_pkg() { printf '%s/registries/%s/nuget-packages/%s' "$T" "$1" "$2"; }  # REG OP

# mknupkg ID VER [TAG] [BLOB]: a nupkg in $WORK (zip of a nuspec and an empty
# net8.0 lib placeholder); TAG adds a file so the bytes differ; BLOB adds 2 MiB
# of incompressible data. Prints the file name.
mknupkg() {
  local id="$1" ver="$2" tag="${3:-}" name d
  name="pk-${id}-${ver}${tag:+-$tag}.nupkg"
  d="$WORK/d-${name}"
  rm -rf "$d" "$WORK/${name}"
  mkdir -p "$d/lib/net8.0"
  : >"$d/lib/net8.0/_._"
  [ -z "$tag" ] || printf '%s' "$tag" >"$d/lib/net8.0/variant.txt"
  [ -z "${4:-}" ] || dd if=/dev/urandom of="$d/lib/net8.0/blob.bin" bs=1024 count=2048 2>/dev/null
  printf '<?xml version="1.0"?>\n<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">\n  <metadata><id>%s</id><version>%s</version><authors>kurra</authors><description>matrix fixture</description></metadata>\n</package>\n' \
    "$id" "$ver" >"$d/${id}.nuspec"
  (cd "$d" && zip -q -X -r "$WORK/${name}" .) || fail_setup "zip ${name}"
  printf '%s' "$name"
}

# mkcfg NAME PASSWORD KEY=URL...: a NuGet.Config in $WORK with the sources and
# Basic credentials for each of them.
mkcfg() {
  local name="$1" pw="$2" s="" c="" kv
  shift 2
  for kv in "$@"; do
    s+="<add key=\"${kv%%=*}\" value=\"${kv#*=}\" />"
    c+="<${kv%%=*}><add key=\"Username\" value=\"x\" /><add key=\"ClearTextPassword\" value=\"${pw}\" /></${kv%%=*}>"
  done
  printf '<configuration><packageSources><clear />%s</packageSources><packageSourceCredentials>%s</packageSourceCredentials></configuration>\n' \
    "$s" "$c" >"$WORK/cfg-${name}.config"
}
mkcfg a "$MX_TOKEN" "hostedA=${URL_A}/v3/index.json"
mkcfg b "$MX_TOKEN" "hostedB=${URL_B}/v3/index.json"
mkcfg m "$MX_TOKEN" "mirrorM=${URL_M}/v3/index.json"
mkcfg c "$MX_TOKEN" "mirrorC=${URL_C}/v3/index.json"
mkcfg bm "$MX_TOKEN" "hostedB=${URL_B}/v3/index.json" "mirrorM=${URL_M}/v3/index.json"
mkcfg wrong "wrong-password" "hostedA=${URL_A}/v3/index.json"
mkcfg wrongm "wrong-password" "mirrorM=${URL_M}/v3/index.json"

# dn DIR CFG SCRIPT: SCRIPT in a fresh SDK container, in /work/DIR with
# NuGet.Config copied from cfg-CFG.config and a packages folder of its own.
dn() {
  local dir="$1" cfg="$2"
  shift 2
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}/passwd:/etc/passwd:ro" -v "${WORK}:/work" -w /work -e HOME=/tmp/home -e DOTNET_CLI_HOME=/tmp/home
    -e "NUGET_PACKAGES=/work/${dir}/pkgs" -e NUGET_HTTP_CACHE_PATH=/tmp/home/httpcache -e "KURRA_PASSWORD=${MX_TOKEN}"
    -e DOTNET_CLI_TELEMETRY_OPTOUT=1 -e DOTNET_NOLOGO=1 -e DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1 -e NO_COLOR=1)
  mx_client dotnet "$DN_IMG" bash -c "mkdir -p /tmp/home /work/${dir} && cd /work/${dir} && cp /work/cfg-${cfg}.config NuGet.Config && $*"
}

# mkproj DIR ID VERSION [ID VERSION...]: a project with exact-version references.
mkproj() {
  local dir="$1"
  shift
  mkdir -p "$WORK/$dir"
  {
    printf '<Project Sdk="Microsoft.NET.Sdk">\n  <PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit></PropertyGroup>\n  <ItemGroup>\n'
    while [ $# -gt 0 ]; do
      printf '    <PackageReference Include="%s" Version="[%s]" />\n' "$1" "$2"
      shift 2
    done
    printf '  </ItemGroup>\n</Project>\n'
  } >"$WORK/${dir}/p.csproj"
}
# restore DIR CFG ID VERSION [FLAGS]: a clean restore of one exact version.
restore() {
  rm -rf "${WORK:?}/$1/pkgs" "${WORK:?}/$1/obj"
  mkproj "$1" "$3" "$4"
  dn "$1" "$2" "dotnet restore p.csproj ${5:-}"
}
assets_has() { grep -qi "\"$2/$3\"" "$WORK/$1/obj/project.assets.json"; } # DIR ID VERSION
restore_ok() { restore "$@" && assets_has "$1" "$3" "$4"; }

# push CFG SOURCE FILE [FLAGS]: real `dotnet nuget push -k <token>`.
push() {
  dn push "$1" "dotnet nuget push /work/$3 -s $2 -k \"\$KURRA_PASSWORD\" ${4:-}"
}
MX_NOTFOUND='NU1101|NU1102'

# --------------------------------------------------------------- versions
mx_check "dotnet 8 client" expect_output '^8\.' dn ver a "dotnet --version"

# ------------------------------------------------------ hosted: the wire
INDEX_A="${URL_A}/v3/index.json"
mx_check "kurra: unauthenticated index answers 401" mx_status 401 "$INDEX_A"
mx_check "kurra: the 401 carries WWW-Authenticate: Basic" mx_expect_header www-authenticate '^Basic ' "$INDEX_A"
mx_check "kurra: Basic auth is accepted on the index (200)" mx_status 200 -H "Authorization: ${MX_BASIC}" "$INDEX_A"
mx_check "kurra: an unknown registry slug is a 404" http 404 "${MX_BASE}/nuget/mx-nuget-none-${RUNID}/v3/index.json"
mx_check "kurra: the unprefixed service index is gone (404)" http 404 "${MX_BASE}/nuget/v3/index.json"
no_repo_signatures() {
  local types
  types="$(get "$INDEX_A" | jq -r '.resources[]."@type"')"
  printf '%s\n' "$types" | grep -q '^RepositorySignatures' && { echo "service index advertises RepositorySignatures"; return 1; }
  printf '%s\n' "$types" | grep -q '^PackageBaseAddress' && printf '%s\n' "$types" | grep -q '^PackagePublish'
}
mx_check "kurra: the hosted service index has publish and flat container but no RepositorySignatures" no_repo_signatures
prefixed_index() {
  local bad
  bad="$(get "$INDEX_A" | jq -r --arg p "${URL_A}/" '.resources[]."@id" | select(startswith($p) | not)')"
  [ -z "$bad" ] || { echo "resource URLs outside ${URL_A}/: ${bad}"; return 1; }
}
mx_check "every resource URL of the hosted service index is under /nuget/<slug>/" prefixed_index
index_304() {
  local etag
  etag="$(mx_header etag -u "x:${MX_TOKEN}" "$INDEX_A")"
  [ -n "$etag" ] || { echo "no ETag"; return 1; }
  http 304 -H "If-None-Match: ${etag}" "$INDEX_A"
}
mx_check "the service index revalidates with its ETag (304)" index_304

# ---------------------------------------------------- hosted A: push, restore
LIB_PKG="$(mknupkg "$LIB" 1.0.0)"
LIB_SHA="$(sha256 <"$WORK/${LIB_PKG}")"
docker cp "$WORK/${LIB_PKG}" "${MX_CURL_CT}:/tmp/lib.nupkg"
mx_check "dotnet nuget push -k <token> publishes to the hosted registry" push a hostedA "$LIB_PKG"
mx_check "the flat container lists the version, under the lowercase id" \
  expect_output '^\["1\.0\.0"\]$' versions "$URL_A" "$LIB"
served_same() { [ "$(get "$(nupkg_url "$URL_A" "$LIB" 1.0.0)" | sha256)" = "$LIB_SHA" ] || { echo "served package differs from the pushed one"; return 1; }; }
mx_check "the served nupkg is byte-identical to the pushed one" served_same
mx_check "dotnet restore with NuGet.Config credentials resolves the hosted package (no NU3004)" restore_ok r-a a "$LIB" 1.0.0
mx_check_fails "dotnet restore with a wrong password fails (401, NU1301)" 'NU1301|401|Unauthorized' restore r-wrong wrong "$LIB" 1.0.0
mx_check "kurra: X-NuGet-ApiKey alone authenticates the push route (409 duplicate, not 401)" \
  mx_status 409 -X PUT -H "X-NuGet-ApiKey: ${MX_TOKEN}" -F "package=@/tmp/lib.nupkg" "${URL_A}/v3/push"
mx_check "kurra: a push without credentials is a 401" mx_status 401 -X PUT -F "package=@/tmp/lib.nupkg" "${URL_A}/v3/push"

# Address prefix in everything the client records.
sources_recorded() {
  grep -q "${URL_A}/v3/index.json" "$WORK/r-a/obj/project.assets.json" || { echo "project.assets.json does not name ${URL_A}/v3/index.json"; return 1; }
  local meta="$WORK/r-a/pkgs/$(lc "$LIB")/1.0.0/.nupkg.metadata"
  grep -q "\"source\": \"${URL_A}/v3/index.json\"" "$meta" || { echo "no source ${URL_A}/v3/index.json in ${meta}:"; cat "$meta"; return 1; }
}
mx_check "the restore's assets file and the package's recorded source are under /nuget/<slug>/" sources_recorded
reg_prefixed() {
  local doc
  doc="$(get "${URL_A}/v3/registration/$(lc "$LIB")/index.json")" || return 1
  printf '%s' "$doc" | jq -e --arg p "${URL_A}/" '[.. | strings | select(startswith("http"))] | all(startswith($p))' >/dev/null \
    || { echo "registration URLs outside ${URL_A}/:"; printf '%s' "$doc" | jq -r '.. | strings | select(startswith("http"))'; return 1; }
  printf '%s' "$doc" | jq -e --arg u "$(nupkg_url "$URL_A" "$LIB" 1.0.0)" '[.. | .packageContent? | strings] | index($u) != null' >/dev/null \
    || { echo "no packageContent ${u}"; return 1; }
}
mx_check "registration lists the version with every URL and packageContent under /nuget/<slug>/" reg_prefixed
lock_file() {
  mkproj lock "$LIB" 1.0.0
  rm -rf "${WORK:?}/lock/pkgs" "${WORK:?}/lock/obj" "${WORK:?}/lock/packages.lock.json"
  dn lock a "dotnet restore p.csproj --use-lock-file" || return 1
  local want
  want="$(sha512b64 <"$WORK/${LIB_PKG}")"
  jq -e --arg h "$want" '[.dependencies[][] | .contentHash] | index($h) != null' "$WORK/lock/packages.lock.json" >/dev/null \
    || { echo "lock file has no content hash ${want}:"; cat "$WORK/lock/packages.lock.json"; return 1; }
  rm -rf "${WORK:?}/lock/pkgs" "${WORK:?}/lock/obj"
  dn lock a "dotnet restore p.csproj --locked-mode"
}
mx_check "a lock file records the pushed package's content hash and a locked-mode restore passes" lock_file

# HEAD and Range on the package.
FILE_URL="$(nupkg_url "$URL_A" "$LIB" 1.0.0)"
LIB_SIZE="$(wc -c <"$WORK/${LIB_PKG}" | tr -d ' ')"
head_file() {
  local h
  h="$(mx_curl -I -u "x:${MX_TOKEN}" "$FILE_URL" | tr -d '\r')"
  printf '%s' "$h" | head -n 1 | grep -q ' 200' || { echo "HEAD: $(printf '%s' "$h" | head -n 1)"; return 1; }
  printf '%s' "$h" | grep -Eqi "^content-length: ${LIB_SIZE}\$" || { echo "no Content-Length ${LIB_SIZE}"; return 1; }
}
mx_check "HEAD on a hosted nupkg: 200 with Content-Length" head_file
range_file() {
  local out
  out="$(mx_curl -u "x:${MX_TOKEN}" -H 'Range: bytes=0-9' -o /dev/null -w '%{http_code} %{size_download}' "$FILE_URL")"
  [ "$out" = "206 10" ] || { echo "range answered: ${out}"; return 1; }
}
mx_check "Range on a hosted nupkg: 206 with 10 bytes" range_file
nuspec_served() { get "$(flat "$URL_A" "$LIB")/1.0.0/$(lc "$LIB").nuspec" | grep -q "<id>${LIB}</id>"; }
mx_check "the nuspec is served as pushed" nuspec_served
mx_check "a package the hosted registry does not have is a 404 (no fall-through)" http 404 "$(flat "$URL_A" Newtonsoft.Json)/index.json"
mx_check "kurra: the registry's search lists the pushed id" \
  expect_output "$LIB" get "${URL_A}/v3/search?q=${PREFIX}&prerelease=true"
mx_check "dotnet package search finds the pushed id through the registry" \
  expect_output "$LIB" dn search a "dotnet package search ${PREFIX} --source hostedA --take 10 --prerelease"

# ------------------------------------------------------ duplicate semantics
mx_check_fails "dotnet nuget push of the same version is rejected (409)" '409 \(Conflict' push a hostedA "$LIB_PKG"
mx_check "dotnet nuget push --skip-duplicate of the same version succeeds" push a hostedA "$LIB_PKG" --skip-duplicate
DUP_PKG="$(mknupkg "$DUP" 1.0.0)"
DUP_SHA="$(sha256 <"$WORK/${DUP_PKG}")"
mx_check "push the package used for the duplicate checks" push a hostedA "$DUP_PKG"
DUP_OTHER="$(mknupkg "$DUP" 1.0.0 other)"
mx_check_fails "different bytes under the same id and version are refused with 409" '409 \(Conflict' push a hostedA "$DUP_OTHER"
DUP_SPELL="$(mknupkg "$DUP" 1.0.0.0 spelled)"
mx_check_fails "the same version spelled 1.0.0.0 is the same version (409)" '409 \(Conflict' push a hostedA "$DUP_SPELL"
DUP_CASE="$(mknupkg "$(lc "$DUP")" 1.0.0 cased)"
mx_check_fails "the same id in another case is the same package (409)" '409 \(Conflict' push a hostedA "$DUP_CASE"
dup_unchanged() {
  [ "$(get "$(nupkg_url "$URL_A" "$DUP" 1.0.0)" | sha256)" = "$DUP_SHA" ] || { echo "the original nupkg changed after the refused pushes"; return 1; }
  [ "$(versions "$URL_A" "$DUP")" = '["1.0.0"]' ] || { echo "versions: $(versions "$URL_A" "$DUP")"; return 1; }
}
mx_check "the original nupkg is byte-identical and nothing else was added after the refused pushes" dup_unchanged

# -------------------------------------------------------------- strict mode
STRICT_PKG="$(mknupkg "$STRICT" 1.0.0)"
mx_check_fails "strict mode: dotnet nuget push is refused with 403 for an id no reservation covers" '403 \(Forbidden' push a hostedA "$STRICT_PKG"
mx_check_fails "strict mode: --skip-duplicate does not hide the refusal (still 403, non-zero)" '403 \(Forbidden' push a hostedA "$STRICT_PKG" --skip-duplicate
mx_check "nothing was stored by the refused pushes (404)" http 404 "$(flat "$URL_A" "$STRICT")/index.json"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  push a hostedA "$STRICT_PKG" && restore_ok r-strict a "$STRICT" 1.0.0
}
mx_check "after reserving the id, the strict-mode push succeeds and restores" add_strict_reservation

# -------------------------------------------------- unlist, relist, deprecate
UNL_PKG1="$(mknupkg "$UNL" 1.0.0)"
UNL_PKG2="$(mknupkg "$UNL" 1.1.0)"
mx_check "push the unlist fixture (1.0.0)" push a hostedA "$UNL_PKG1"
mx_check "push the unlist fixture (1.1.0)" push a hostedA "$UNL_PKG2"
listed() { # ID VERSION -> true/false
  get "${URL_A}/v3/registration/$(lc "$1")/index.json" | jq -r --arg v "$2" '[.items[].items[] | .catalogEntry | select(.version == $v) | .listed] | first'
}
unlist_flow() {
  [ "$(listed "$UNL" 1.1.0)" = true ] || { echo "1.1.0 not listed before"; return 1; }
  dn del a "dotnet nuget delete ${UNL} 1.1.0 -s hostedA -k \"\$KURRA_PASSWORD\" --non-interactive" || return 1
  [ "$(listed "$UNL" 1.1.0)" = false ] || { echo "registration does not mark 1.1.0 unlisted"; return 1; }
  [ "$(listed "$UNL" 1.0.0)" = true ] || { echo "1.0.0 was unlisted too"; return 1; }
  [ "$(versions "$URL_A" "$UNL")" = '["1.0.0","1.1.0"]' ] || { echo "version list: $(versions "$URL_A" "$UNL")"; return 1; }
  get "${URL_A}/v3/search?q=${UNL}&prerelease=true" | jq -e --arg id "$UNL" '[.data[] | select(.id == $id) | .versions[].version] | index("1.1.0") == null and index("1.0.0") != null' >/dev/null \
    || { echo "search still lists the unlisted version"; return 1; }
  restore_ok r-unl a "$UNL" 1.1.0 || { echo "an exact restore of the unlisted version failed"; return 1; }
}
mx_check "dotnet nuget delete unlists: hidden from search and registration, still restorable by exact version" unlist_flow
relist_flow() {
  [ "$(mx_curl -o /dev/null -w '%{http_code}' -X POST -u "x:${MX_TOKEN}" "${URL_A}/v3/push/${UNL}/1.1.0")" = 200 ] || { echo "relist failed"; return 1; }
  [ "$(listed "$UNL" 1.1.0)" = true ]
}
mx_check "a POST to the push path relists the version" relist_flow

DEP_PKG="$(mknupkg "$DEP" 1.0.0)"
mx_check "push the deprecation fixture" push a hostedA "$DEP_PKG"
deprecate_flow() {
  local path
  path="$(admin_pkg "$REG_A" "$DEP")/versions/1.0.0/deprecation"
  local body='{"reasons":["Legacy"],"message":"matrix deprecation","alternate_package":{"id":"Other.Package","range":"[2.0.0,)"}}'
  [ "$(admin PUT "$path" "$body")" = 200 ] || { echo "deprecation failed"; return 1; }
  get "${URL_A}/v3/registration/$(lc "$DEP")/index.json" | jq -e '[.items[].items[] | .catalogEntry.deprecation.reasons] | first | index("Legacy") != null' >/dev/null \
    || { echo "registration has no deprecation"; return 1; }
  [ "$(listed "$DEP" 1.0.0)" = true ] || { echo "deprecation unlisted the version"; return 1; }
  mkproj dep "$DEP" 1.0.0
  rm -rf "${WORK:?}/dep/pkgs" "${WORK:?}/dep/obj"
  local out
  out="$(dn dep a "dotnet restore p.csproj && dotnet list p.csproj package --deprecated" 2>&1)" || { echo "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi 'Legacy' && printf '%s' "$out" | grep -q 'Other.Package' || { echo "list package --deprecated did not show the reason and alternative:"; echo "$out"; return 1; }
  [ "$(admin DELETE "$path")" = 200 ] || { echo "clear failed"; return 1; }
  rm -rf "${WORK:?}/dep/pkgs" "${WORK:?}/dep/obj"
  out="$(dn dep a "dotnet restore p.csproj && dotnet list p.csproj package --deprecated" 2>&1)" || { echo "$out"; return 1; }
  ! printf '%s' "$out" | grep -qi 'Legacy' || { echo "still deprecated after clearing:"; echo "$out"; return 1; }
}
mx_check "deprecation admin route: dotnet list package --deprecated shows reason and alternative, clearing removes it" deprecate_flow

# ---------------------------------------------------------- remove, restore
RM_PKG="$(mknupkg "$RMV" 1.0.0)"
RM_SHA="$(sha256 <"$WORK/${RM_PKG}")"
mx_check "push the package used for removal" push a hostedA "$RM_PKG"
mx_check "a pinned restore works before removal" restore_ok r-rm1 a "$RMV" 1.0.0
remove_flow() {
  local body="{\"package\":\"${RMV}\",\"version\":\"1.0.0\",\"reason\":\"matrix\"}"
  [ "$(admin POST "$(admin_pkg "$REG_A" remove)" "$body")" = 200 ] || { echo "removal failed"; return 1; }
  http 404 "$(nupkg_url "$URL_A" "$RMV" 1.0.0)" || return 1
  http 404 "$(flat "$URL_A" "$RMV")/index.json" || return 1
  local out
  out="$(restore r-rm2 a "$RMV" 1.0.0 2>&1)" && { echo "a pinned restore succeeded after removal"; return 1; }
  printf '%s' "$out" | grep -Eq "$MX_NOTFOUND" || { echo "$out"; return 1; }
}
mx_check "removal: the package is a 404 and a pinned restore on a clean cache fails (NU1101)" remove_flow
mx_check_fails "a removed version cannot be pushed again (403, not a 409 that --skip-duplicate would hide)" '403 \(Forbidden' push a hostedA "$RM_PKG" --skip-duplicate
restore_removed() {
  local body="{\"package\":\"${RMV}\",\"version\":\"1.0.0\"}"
  [ "$(admin POST "$(admin_pkg "$REG_A" restore)" "$body")" = 200 ] || { echo "restore failed"; return 1; }
  restore_ok r-rm3 a "$RMV" 1.0.0 || return 1
  [ "$(get "$(nupkg_url "$URL_A" "$RMV" 1.0.0)" | sha256)" = "$RM_SHA" ] || { echo "the restored package differs from the pushed one"; return 1; }
}
mx_check "restore: the admin restore route brings the version back, byte-identical" restore_removed

# ----------------------------------------------- independent hosted registries
LIB_B_PKG="$(mknupkg "$LIB" 2.0.0)"
mx_check "push the same id to hosted registry B (2.0.0)" push b hostedB "$LIB_B_PKG"
independent() {
  [ "$(versions "$URL_A" "$LIB")" = '["1.0.0"]' ] || { echo "A lists: $(versions "$URL_A" "$LIB")"; return 1; }
  [ "$(versions "$URL_B" "$LIB")" = '["2.0.0"]' ] || { echo "B lists: $(versions "$URL_B" "$LIB")"; return 1; }
  restore_ok r-b b "$LIB" 2.0.0 || return 1
  grep -q "\"source\": \"${URL_B}/v3/index.json\"" "$WORK/r-b/pkgs/$(lc "$LIB")/2.0.0/.nupkg.metadata" || { echo "B's package does not record B as its source"; return 1; }
  local out
  out="$(restore r-a2 a "$LIB" 2.0.0 2>&1)" && { echo "A served B's version"; return 1; }
  printf '%s' "$out" | grep -Eq "$MX_NOTFOUND" || { echo "$out"; return 1; }
}
mx_check "the same id in two hosted registries is two independent packages" independent

# ------------------------------------------------------------------ mirrors
mirror_index() {
  local doc types
  doc="$(get "${URL_M}/v3/index.json")" || return 1
  printf '%s' "$doc" | jq -e --arg p "${URL_M}/" '[.resources[]."@id"] | all(startswith($p))' >/dev/null || { echo "URLs outside ${URL_M}/:"; printf '%s' "$doc" | jq -r '.resources[]."@id"'; return 1; }
  types="$(printf '%s' "$doc" | jq -r '.resources[]."@type"')"
  printf '%s\n' "$types" | grep -Eq '^(PackagePublish|RepositorySignatures)' && { echo "the mirror advertises a publish or signature resource"; return 1; }
  printf '%s\n' "$types" | grep -q '^PackageBaseAddress' && printf '%s\n' "$types" | grep -q '^RegistrationsBaseUrl' && printf '%s\n' "$types" | grep -q '^SearchQueryService'
}
mx_check "a mirror's service index has only flat container, registration and search, all under its prefix" mirror_index
mx_check "a write to a mirror is a 405" mx_status 405 -X PUT -u "x:${MX_TOKEN}" -F "package=@/tmp/lib.nupkg" "${URL_M}/v3/push"

mx_check "dotnet restore through a mirror without a credential" restore_ok r-m m "$UP" 1.0.0
mirror_source() { grep -q "\"source\": \"${URL_M}/v3/index.json\"" "$WORK/r-m/pkgs/$(lc "$UP")/1.0.0/.nupkg.metadata"; }
mx_check "the mirror's package records the mirror as its source" mirror_source
mx_check "dotnet restore through a mirror with an upstream credential" restore_ok r-c c "$UP" 1.0.0
mirror_registration() {
  local base
  for base in "$URL_M" "$URL_C"; do
    # The catalog is not proxied, so catalogEntry's own catalog URL is left alone.
    get "${base}/v3/registration/$(lc "$UP")/index.json" | jq -e --arg p "${base}/" '[.. | strings | select(startswith("http") and (contains("/catalog/") | not))] | length > 0 and all(startswith($p))' >/dev/null \
      || { echo "registration via ${base} is not under its prefix:"; get "${base}/v3/registration/$(lc "$UP")/index.json" | jq -r '.. | strings | select(startswith("http"))'; return 1; }
  done
}
mx_check "a mirror's registration is rewritten under its prefix (second host included), with and without a credential" mirror_registration
mirror_search() {
  local base
  for base in "$URL_M" "$URL_C"; do
    get "${base}/v3/search?q=MxUp&prerelease=true" | jq -e --arg p "${base}/v3/registration/" --arg id "$UP" '[.data[] | select(.id == $id) | .["@id"]] | length == 1 and all(startswith($p))' >/dev/null \
      || { echo "search via ${base}:"; get "${base}/v3/search?q=MxUp&prerelease=true"; return 1; }
  done
}
mx_check "a mirror's search result points at its own registration routes" mirror_search
no_auth_without_cred() { ! fake_requests | grep -E '^(index|other) m ' | grep -q 'auth=yes'; }
mx_check "the mirror without a credential sent the fake no Authorization header" no_auth_without_cred
credential_seen() {
  local reqs
  reqs="$(fake_requests)"
  printf '%s\n' "$reqs" | grep -q '^index c GET /c/v3/index.json auth=yes' || { echo "the service index request carried no Authorization:"; printf '%s\n' "$reqs" | grep ' c '; return 1; }
  printf '%s\n' "$reqs" | grep -q "^index c GET /c/flat/$(lc "$UP")/1.0.0/.*nupkg auth=yes" || { echo "the package request carried no Authorization:"; printf '%s\n' "$reqs" | grep ' c '; return 1; }
  ! printf '%s\n' "$reqs" | grep '^other ' | grep -q 'auth=yes' || { echo "the credential reached the second host:"; printf '%s\n' "$reqs" | grep '^other '; return 1; }
  printf '%s\n' "$reqs" | grep -q '^other c GET /c/reg/' || { echo "the second host never saw a registration request"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the index host and never to the second host" credential_seen
mx_check_fails "a restore through a mirror with a wrong kurra password fails (401)" 'NU1301|401|Unauthorized' restore r-mw wrongm "$UP" 1.0.0

# ------------------------------------------------- guardrail, ever-hosted deny
SHADOW_PKG="$(mknupkg "$SHADOW" 9.0.0)"
mx_check "the mirror serves, and caches, a public id before a hosted registry publishes it" restore_ok r-sh1 m "$SHADOW" 1.0.0
mx_check "the credentialed mirror caches it too" restore_ok r-sh2 c "$SHADOW" 1.0.0
mx_check_fails "the public-id guardrail refuses a push of an id the tenant's mirrors serve (403)" '403 \(Forbidden' push b hostedB "$SHADOW_PKG"
mx_check "no hosted copy was stored by the refused push (404)" http 404 "$(flat "$URL_B" "$SHADOW")/index.json"
OVERRIDE_BODY="{\"ecosystem\":\"nuget\",\"name\":\"${SHADOW}\"}"
[ "$(admin PUT "${T}/shadow-overrides" "$OVERRIDE_BODY")" = 200 ] || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=nuget&name=${SHADOW}'"
mx_check "after an admin override the same push succeeds" push b hostedB "$SHADOW_PKG"
shadow_denied() {
  local slug base lid
  lid="$(lc "$SHADOW")"
  for slug in "$SM" "$SC" "$SEEDED"; do
    base="${MX_BASE}/nuget/${slug}"
    http 404 "$(flat "$base" "$SHADOW")/index.json" || return 1
    http 404 "$(nupkg_url "$base" "$SHADOW" 1.0.0)" || return 1
    http 404 "$(flat "$base" "$SHADOW")/1.0.0/${lid}.nuspec" || return 1
    http 404 "${base}/v3/registration/${lid}/index.json" || return 1
    get "${base}/v3/search?q=MxShadow&prerelease=true" | jq -e --arg id "$SHADOW" '[.data[] | select(.id == $id)] | length == 0' >/dev/null || { echo "search via ${slug} still lists ${SHADOW}"; return 1; }
  done
}
mx_check "every mirror answers 404 for an id a hosted registry published: version list, cached package, nuspec, registration, search" shadow_denied
mx_check_fails "a restore of that id through the mirror finds nothing (NU1101)" "$MX_NOTFOUND" restore r-sh3 m "$SHADOW" 1.0.0
mx_check "a hosted source and a mirror source together: the hosted id restores with no source mapping" restore_ok r-bm b "$SHADOW" 9.0.0
two_sources() {
  restore_ok r-bm2 bm "$SHADOW" 9.0.0 || return 1
  grep -q "\"source\": \"${URL_B}/v3/index.json\"" "$WORK/r-bm2/pkgs/$(lc "$SHADOW")/9.0.0/.nupkg.metadata" || { echo "the package did not come from the hosted source"; return 1; }
  local out
  out="$(restore r-bm3 bm "$SHADOW" 1.0.0 2>&1)" && { echo "the public version was served through the mirror"; return 1; }
  printf '%s' "$out" | grep -Eq "$MX_NOTFOUND" || { echo "$out"; return 1; }
}
mx_check "with both sources the hosted version is chosen and the public one is refused by the mirror (no NU1301)" two_sources

# -------------------------------------------------------------- oversize
BIG_PKG="$(mknupkg "$BIG" 1.0.0 "" blob)"
mx_check_fails "dotnet nuget push of a ~2 MiB package is rejected with 413 (the stack sets 1 MiB)" '413|Request Entity Too Large' push a hostedA "$BIG_PKG"
mx_check "the rejected oversize package was not stored (404)" http 404 "$(flat "$URL_A" "$BIG")/index.json"

# ================================================================ delivery mode
# Hosted registry A (LIB 1.0.0, LIB_SHA) and the mirror (UP 1.0.0, cached by
# the restores above).
mx_dlv_restore "$REG_A" "$REG_M"
DLV_HOSTED_URL="$(nupkg_url "$URL_A" "$LIB" 1.0.0)"
DLV_MIRROR_URL="$(nupkg_url "$URL_M" "$UP" 1.0.0)"
DLV_UPSTREAM_SHA="$(curl -sf "http://localhost:${FAKE_PORT}/m/flat/$(lc "$UP")/1.0.0/$(lc "$UP").1.0.0.nupkg" | sha256)"
dl_known() { [ -n "$DLV_UPSTREAM_SHA" ] && [ "$DLV_UPSTREAM_SHA" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ]; }
mx_check "delivery: the upstream's package hash is known" dl_known

# dl_restore CFG ID VERSION SHA256: a clean restore (each dotnet run is a new
# container, so its HTTP cache is empty, and a new packages folder) whose
# restored .nupkg hashes to SHA256.
dl_restore() {
  local dir="dl-$RANDOM$RANDOM" got
  restore_ok "$dir" "$1" "$2" "$3" || return 1
  got="$(sha256 <"$WORK/${dir}/pkgs/$(lc "$2")/$3/$(lc "$2").$3.nupkg")"
  [ "$got" = "$4" ] || { echo "the restored package hashes to ${got}, expected ${4}"; return 1; }
}

mx_check "delivery proxy: dotnet restores a hosted nupkg, storage untouched" mx_dlv_proxy "$REG_A" dl_restore a "$LIB" 1.0.0 "$LIB_SHA"
mx_check "delivery proxy: dotnet restores through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_restore m "$UP" 1.0.0 "$DLV_UPSTREAM_SHA"
mx_check "delivery redirect: the hosted nupkg answers 307 to storage" mx_dlv_307 "$REG_A" -u "x:${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's nupkg answers 307 to storage" mx_dlv_307 "$REG_M" -u "x:${MX_TOKEN}" "$DLV_MIRROR_URL"
dl_streams() {
  http 200 "$(flat "$URL_A" "$LIB")/index.json" && http 200 "$(flat "$URL_A" "$LIB")/1.0.0/$(lc "$LIB").nuspec" &&
    http 200 "${URL_A}/v3/registration/$(lc "$LIB")/index.json" && mx_status 401 "$DLV_HOSTED_URL"
}
mx_check "delivery redirect: the version list, nuspec and registration stream (200) and an unauthenticated nupkg GET is 401" dl_streams
mx_check "delivery redirect: the hosted nupkg's bytes through the redirect are what was pushed" mx_dlv_bytes "$LIB_SHA" -u "x:${MX_TOKEN}" "$DLV_HOSTED_URL"
mx_check "delivery redirect: the mirror's nupkg bytes through the redirect are the upstream's" mx_dlv_bytes "$DLV_UPSTREAM_SHA" -u "x:${MX_TOKEN}" "$DLV_MIRROR_URL"
mx_check "delivery redirect: dotnet restores a hosted nupkg from storage (no Authorization)" mx_dlv_redirect "$REG_A" dl_restore a "$LIB" 1.0.0 "$LIB_SHA"
mx_check "delivery redirect: dotnet restores through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_restore m "$UP" 1.0.0 "$DLV_UPSTREAM_SHA"

# ================================================================ blocked versions
# A manual block keeps the version out of the flat-container index (restore
# resolves from it), marks it unlisted and deprecated in registration, drops it
# from search and refuses its download with 451. Hosted: BLK 2.0.0 of registry
# A (1.0.0 stays). Mirror: UP 1.0.0, the only version its upstream serves.
BLK="${PREFIX}.Blk"
is() { [ "$1" = "$2" ] || { echo "got '$1', expected '$2'"; return 1; }; } # GOT WANT
# The blocks are set in this shell, so their cleanup is registered here too.
mx_on_exit "mx_unblock nuget true '$(lc "$BLK")' 2.0.0"
mx_on_exit "mx_unblock nuget false '$(lc "$UP")' 1.0.0"
# float_restore DIR CFG ID RANGE: restore with a floating range on a clean
# cache and print the version it resolved to.
float_restore() {
  local out
  rm -rf "${WORK:?}/$1"
  mkdir -p "$WORK/$1"
  printf '<Project Sdk="Microsoft.NET.Sdk">\n  <PropertyGroup><TargetFramework>net8.0</TargetFramework><NuGetAudit>false</NuGetAudit></PropertyGroup>\n  <ItemGroup>\n    <PackageReference Include="%s" Version="%s" />\n  </ItemGroup>\n</Project>\n' "$3" "$4" >"$WORK/$1/p.csproj"
  out="$(dn "$1" "$2" "dotnet restore p.csproj" 2>&1)" || { printf '%s\n' "$out" >&2; return 1; }
  jq -r '.libraries | keys[]' "$WORK/$1/obj/project.assets.json" | grep -i "^$3/" | head -n 1 | cut -d/ -f2
}
blk_versions_lack() { # BASE ID VERSION
  local v
  v="$(get "$(flat "$1" "$2")/index.json" | jq -c '.versions')" || return 1
  ! printf '%s' "$v" | grep -q "\"$3\"" || { echo "index.json still lists $3: $v"; return 1; }
}
blk_search_lacks() { # BASE ID Q VERSION
  get "$1/v3/search?q=$3&prerelease=true" | jq -e --arg id "$2" --arg v "$4" '[.data[] | select(.id == $id) | .versions[]? | select(.version == $v)] | length == 0' >/dev/null \
    || { echo "search still lists $2 $4:"; get "$1/v3/search?q=$3&prerelease=true" | jq -c --arg id "$2" '.data[] | select(.id == $id)'; return 1; }
}
blk_registration_marked() { # BASE ID VERSION: unlisted and deprecated with the reason
  get "$1/v3/registration/$(lc "$2")/index.json" | jq -e --arg v "$3" --arg r "$MX_BLOCK_REASON" '
    [.items[].items[] | .catalogEntry | select(.version == $v)] | length == 1 and all(.listed == false and ((.deprecation | tostring) | contains($r)))' >/dev/null \
    || { echo "registration does not mark $3 unlisted and deprecated:"; get "$1/v3/registration/$(lc "$2")/index.json" | jq -c '[.items[].items[] | .catalogEntry | {version, listed, deprecation}]'; return 1; }
}
blk_reason() { mx_curl -u "x:${MX_TOKEN}" "$1" | grep -qF "$MX_BLOCK_REASON"; } # URL

BLK_PKG1="$(mknupkg "$BLK" 1.0.0)"
BLK_PKG2="$(mknupkg "$BLK" 2.0.0)"
mx_check "blocked hosted: push 1.0.0 of an id" push a hostedA "$BLK_PKG1"
mx_check "blocked hosted: push 2.0.0 of an id" push a hostedA "$BLK_PKG2"
mx_check "blocked hosted: floating * resolves 2.0.0 before the block" is "$(float_restore f-pre a "$BLK" '*')" 2.0.0
mx_check "blocked hosted: the block on 2.0.0 is set (201)" is "$(mx_block nuget true "$(lc "$BLK")" 2.0.0)" 201
mx_check "blocked hosted: index.json leaves 2.0.0 out" blk_versions_lack "$URL_A" "$BLK" 2.0.0
mx_check "blocked hosted: index.json still lists 1.0.0" expect_output '"1\.0\.0"' versions "$URL_A" "$BLK"
mx_check "blocked hosted: registration marks 2.0.0 unlisted and deprecated with the reason" blk_registration_marked "$URL_A" "$BLK" 2.0.0
mx_check "blocked hosted: search drops 2.0.0" blk_search_lacks "$URL_A" "$BLK" "$BLK" 2.0.0
mx_check "blocked hosted: floating * resolves 1.0.0" is "$(float_restore f-blk a "$BLK" '*')" 1.0.0
mx_check "blocked hosted: floating [1.0.0,3.0.0) resolves 1.0.0" is "$(float_restore f-blk2 a "$BLK" '[1.0.0,3.0.0)')" 1.0.0
mx_check_fails "blocked hosted: an exact restore of 2.0.0 finds nothing" "$MX_NOTFOUND|451|NU1301" restore r-blk a "$BLK" 2.0.0
mx_check "blocked hosted: the 2.0.0 package answers 451" http 451 "$(nupkg_url "$URL_A" "$BLK" 2.0.0)"
mx_check "blocked hosted: the 451 body carries the reason" blk_reason "$(nupkg_url "$URL_A" "$BLK" 2.0.0)"
mx_check "blocked hosted: unblocking answers 204" is "$(mx_unblock nuget true "$(lc "$BLK")" 2.0.0)" 204
mx_check "blocked hosted: after the unblock floating * resolves 2.0.0 again" is "$(float_restore f-unb a "$BLK" '*')" 2.0.0

mx_check "blocked mirror: the block on the upstream's 1.0.0 is set (201)" is "$(mx_block nuget false "$(lc "$UP")" 1.0.0)" 201
mx_check "blocked mirror: index.json leaves 1.0.0 out" blk_versions_lack "$URL_M" "$UP" 1.0.0
mx_check "blocked mirror: registration marks 1.0.0 unlisted and deprecated with the reason" blk_registration_marked "$URL_M" "$UP" 1.0.0
mx_check "blocked mirror: search drops 1.0.0" blk_search_lacks "$URL_M" "$UP" MxUp 1.0.0
mx_check_fails "blocked mirror: floating * finds nothing to resolve" "$MX_NOTFOUND|NU1103|451" float_restore f-mblk m "$UP" '*'
mx_check_fails "blocked mirror: an exact restore of 1.0.0 finds nothing" "$MX_NOTFOUND|451|NU1301" restore r-mblk m "$UP" 1.0.0
mx_check "blocked mirror: the 1.0.0 package answers 451" http 451 "$(nupkg_url "$URL_M" "$UP" 1.0.0)"
mx_check "blocked mirror: the 451 body carries the reason" blk_reason "$(nupkg_url "$URL_M" "$UP" 1.0.0)"
mx_check "blocked mirror: unblocking answers 204" is "$(mx_unblock nuget false "$(lc "$UP")" 1.0.0)" 204
mx_check "blocked mirror: after the unblock floating * resolves 1.0.0 again" is "$(float_restore f-munb m "$UP" '*')" 1.0.0

mx_finish

