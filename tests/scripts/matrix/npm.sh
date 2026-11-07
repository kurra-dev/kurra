#!/usr/bin/env bash
# npm against hosted and mirror registries, with real npm 10 (node:22) and
# npm 11 (node:24) in containers. Each run creates two hosted registries and
# one mirror (of a throwaway fake registry container: nothing reaches
# registry.npmjs.org) and removes them at exit. Every npm command gets its own
# HOME, userconfig and cache under a temp dir, never the host's.
#   publish/install: scoped and unscoped publish, lockfile `resolved` URLs
#     carry /npm/<slug>/, the packument has `time`, `npm install --before`,
#     `npm view`, `whoami`, `ping`, `audit`
#   writes: a duplicate publish is refused and keeps the original tarball;
#     strict mode refuses an unreserved name until it is reserved; deprecate,
#     dist-tag add/rm; `npm owner add` is refused and removes nothing
#   unpublish: a publish-only token gets 403 and the version stays; with
#     npm:delete a pinned lockfile install 404s on a clean cache and an
#     admin restore brings it back
#   isolation: the same name in two hosted registries is two packages; a
#     mirror answers 403 for a name a hosted registry ever published, and its
#     audit route does not forward that name upstream
#   limits: an oversize publish is 413
#   delivery mode: in proxy mode npm 10, npm 11, pnpm and yarn 1 download a
#     tarball without touching storage; in redirect mode the hosted and the
#     mirror registry answer 307 to a presigned URL, the clients follow it
#     with no Authorization header and install the same bytes; yarn 1, which
#     would send its token to storage, is streamed to by kurra instead
# Hosted versions cannot be deleted, so each run leaves uniquely named
# packages on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

NPM10_IMG="node:22"
NPM11_IMG="node:24"
PY_IMG="python:3-alpine"
mx_pull "$NPM10_IMG"
mx_pull "$NPM11_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
# pnpm for the delivery-mode checks, installed once from the public registry.
NODETOOLS="${MX_STATE}/nodetools"
mkdir -p "$NODETOOLS"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mx-npm-a-${RUNID}"
SB="mx-npm-b-${RUNID}"
SM="mx-npm-m-${RUNID}"
SCOPE="@mxa${RUNID}"
PLAIN="mxp${RUNID}-plain"
UNP="mxp${RUNID}-unp"
N11="mxp${RUNID}-n11"
SCOPED="${SCOPE}/lib"
STRICT="mxz${RUNID}-strict"
UPSTREAM_PKG="mxup${RUNID}"
SHADOW="mxshadow${RUNID}"
BIG="mxp${RUNID}-big"
URL_A="${MX_BASE}/npm/${SA}"
URL_B="${MX_BASE}/npm/${SB}"
URL_M="${MX_BASE}/npm/${SM}"

# Fake upstream registry: a container on a random host port that the mirror
# reaches through the host gateway (allowlisted by stack.sh).
FAKE_CT="kurra-matrix-fakenpm-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 \
  -v "${PWD}/tests/scripts/matrix/files/fake-npm-registry.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 "$UPSTREAM_PKG" "$SHADOW" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/-/ping" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/-/ping" || fail_setup "fake registry did not start"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }

create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
REG_A="$(create_registry "{\"ecosystem\":\"npm\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}")"
REG_B="$(create_registry "{\"ecosystem\":\"npm\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}")"
REG_M="$(create_registry "{\"ecosystem\":\"npm\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"http://host.docker.internal:${FAKE_PORT}\"}")"

reserve() { # REGISTRY PATTERN [EXTRA-JSON] -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"${3:-}}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$SCOPE")" = 201 ] || fail_setup "reserve ${SCOPE}"
[ "$(reserve "$REG_A" "mxp${RUNID}-*")" = 201 ] || fail_setup "reserve mxp${RUNID}-*"
# Registry B publishes names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
# SHADOW is served by the mirror's upstream, so publishing it needs the override.
OVERRIDE_BODY="{\"ecosystem\":\"npm\",\"name\":\"${SHADOW}\"}"
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PUT -d "$OVERRIDE_BODY" "${T}/shadow-overrides")" = 200 ] \
  || fail_setup "shadow override for ${SHADOW}"
mx_on_exit "mx_api -o /dev/null -X DELETE '${T}/shadow-overrides?ecosystem=npm&name=${SHADOW}'"

# Tokens: MX_TOKEN (admin, holds npm:delete) and a publisher token that can
# publish but not unpublish.
PUB="$(mx_mint_token "kurra-matrix-npm-pub-${MX_RUN}" pull,publish)"
PUB_TOKEN="$(printf '%s' "$PUB" | jq -r '.plaintext // empty')"
[ -n "$PUB_TOKEN" ] || fail_setup "could not mint the publish-only token"
mx_on_exit "mx_drop_principal $(printf '%s' "$PUB" | jq -r .sp)"

write_npmrc() { # FILE TOKEN
  {
    for s in "$SA" "$SB" "$SM"; do
      printf '//localhost:8080/npm/%s/:_authToken=%s\n' "$s" "$2"
    done
  } >"$WORK/$1"
}
write_npmrc npmrc "$MX_TOKEN"
write_npmrc npmrc-pub "$PUB_TOKEN"
mkdir -p "$WORK/cache"
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

# ----------------------------------------------------------------- helpers
IMG="$NPM10_IMG"
NPMRC=npmrc
CACHE=main
# npm_run CMD: run `sh -c CMD` in a node container with its own HOME,
# userconfig and cache; /work is the shared temp dir.
npm_run() {
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -v "${NODETOOLS}:/tools" -w /work -e HOME=/tmp/home
    -e "npm_config_userconfig=/work/${NPMRC}" -e "npm_config_cache=/work/cache/${CACHE}"
    -e npm_config_update_notifier=false -e npm_config_fund=false -e npm_config_audit=false)
  mx_client npm "$IMG" sh -c "$1"
}
npm_pub() { NPMRC=npmrc-pub npm_run "$1"; }
npm11() { IMG="$NPM11_IMG" CACHE=n11 npm_run "$1"; }

mkpkg() { # DIR NAME VERSION
  mkdir -p "$WORK/$1"
  printf '{"name":"%s","version":"%s","main":"index.js"}\n' "$2" "$3" >"$WORK/$1/package.json"
  echo "module.exports = '$2@$3'" >"$WORK/$1/index.js"
}
publish() { # DIR NAME VERSION URL
  mkpkg "$1" "$2" "$3"
  npm_run "cd $1 && npm publish --registry $4/"
}
fresh_consumer() { # DIR
  rm -rf "${WORK:?}/$1"
  mkdir -p "$WORK/$1"
  printf '{"name":"consumer","version":"1.0.0","private":true}\n' >"$WORK/$1/package.json"
}
install() { # DIR URL SPEC [NPM-ARGS]
  fresh_consumer "$1"
  npm_run "cd $1 && npm install $3 --registry $2/ ${4:-}"
}
resolved_under() { # DIR URL: every resolved URL of the lockfile starts with URL/
  jq -e --arg p "$2/" '[.packages[] | .resolved? | select(. != null)] | length > 0 and all(startswith($p))' \
    "$WORK/$1/package-lock.json" >/dev/null || {
    echo "lockfile resolved URLs are not all under $2/:"
    jq -r '.packages[] | .resolved? | select(. != null)' "$WORK/$1/package-lock.json"
    return 1
  }
}
sha256() { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
tarball_sha() { # URL PKG TOKEN: sha256 of the version tarball named by npm view
  local t
  t="$(npm_run "npm view $2 dist.tarball --registry $1/")" || return 1
  mx_curl -f -H "Authorization: Bearer $3" "$t" | sha256
}
packument() { mx_curl -f -H "Authorization: Bearer ${MX_TOKEN}" "$1/$2"; }
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}

# --------------------------------------------------------------- versions
mx_check "npm 10 client (node:22)" expect_output '^10\.' npm_run "npm --version"
mx_check "npm 11 client (node:24)" expect_output '^11\.' npm11 "npm --version"

# --------------------------------------------- hosted registry A: publish
mx_check "publish an unscoped package (1.0.0)" publish p-plain1 "$PLAIN" 1.0.0 "$URL_A"
mx_check "publish a second unscoped version (1.1.0)" publish p-plain2 "$PLAIN" 1.1.0 "$URL_A"
mx_check "publish a scoped package" publish p-scoped "$SCOPED" 1.0.0 "$URL_A"
mx_check "npm view lists the versions and the latest dist-tag" \
  expect_output '^1\.0\.0.*1\.1\.0|1\.1\.0' npm_run "npm view ${PLAIN} versions dist-tags.latest --registry ${URL_A}/"
mx_check "the packument tarball URL is under /npm/<slug>/" \
  expect_output "${URL_A}/${PLAIN}/-/" npm_run "npm view ${PLAIN} dist.tarball --registry ${URL_A}/"
has_time() { packument "$URL_A" "$PLAIN" | jq -e '.time["1.0.0"] and .time["1.1.0"] and .time.modified' >/dev/null; }
mx_check "the packument has a publish time for each version" has_time

install_and_check() { # DIR URL SPEC
  install "$1" "$2" "$3" >/dev/null || return 1
  resolved_under "$1" "$2"
}
mx_check "npm install of the unscoped package: lockfile resolved is under /npm/<slug>/" install_and_check c-plain "$URL_A" "$PLAIN"
mx_check "npm install of the scoped package: lockfile resolved is under /npm/<slug>/" install_and_check c-scoped "$URL_A" "$SCOPED"

future() { date -u -d '+1 day' +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -v+1d +%Y-%m-%dT%H:%M:%SZ; }
mx_check "npm install --before a later date picks the package" install c-before "$URL_A" "$PLAIN" "--before $(future)"
mx_check_fails "npm install --before an earlier date finds no version (uses the packument time)" 'ENOVERSIONS|ETARGET|No matching version|No versions available' \
  install c-before-old "$URL_A" "$PLAIN" "--before 2001-01-01"

mx_check "npm whoami answers" expect_output '.+' npm_run "npm whoami --registry ${URL_A}/"
mx_check "npm ping answers" expect_output 'PONG' npm_run "npm ping --registry ${URL_A}/"
audit_a() { install c-audit "$URL_A" "$PLAIN" >/dev/null && npm_run "cd c-audit && npm audit --audit-level=low --registry ${URL_A}/"; }
mx_check "npm audit against a hosted registry finds nothing" expect_output '0 vulnerabilities|no vulnerabilities' audit_a

# --------------------------------------------------------- duplicate publish
ORIG_SHA="$(tarball_sha "$URL_A" "${PLAIN}@1.0.0" "$MX_TOKEN" 2>/dev/null || true)"
mx_check "tarball of 1.0.0 downloads" bash -c "[ -n '${ORIG_SHA}' ]"
mx_check_fails "publishing the same version again is refused" 'E403|E409|403|409|previously published|cannot publish over' \
  publish p-plain1 "$PLAIN" 1.0.0 "$URL_A"
same_tarball() { [ "$(tarball_sha "$URL_A" "${PLAIN}@1.0.0" "$MX_TOKEN")" = "$ORIG_SHA" ] || { echo "tarball changed after the duplicate"; return 1; }; }
mx_check "the original tarball is byte-identical after the duplicate publish" same_tarball

# ------------------------------------------------------------- strict mode
mx_check_fails "strict mode refuses a name no reservation covers" 'E403|403|reserv|strict' \
  publish p-strict "$STRICT" 1.0.0 "$URL_A"
add_strict_reservation() {
  [ "$(reserve "$REG_A" "$STRICT")" = 201 ] || { echo "reservation not created"; return 1; }
  publish p-strict "$STRICT" 1.0.0 "$URL_A" && npm_run "npm view ${STRICT} version --registry ${URL_A}/" | grep -q 1.0.0
}
mx_check "after reserving the name, the strict-mode publish succeeds" add_strict_reservation

# ------------------------------------------------------------ deprecate/tags
mx_check "npm deprecate sets the message" npm_run "npm deprecate '${PLAIN}@1.0.0' 'mx matrix deprecated' --registry ${URL_A}/"
mx_check "the deprecation shows in npm view" expect_output 'mx matrix deprecated' \
  npm_run "npm view ${PLAIN}@1.0.0 deprecated --registry ${URL_A}/"
deprecated_install_warn() { install c-depr "$URL_A" "${PLAIN}@1.0.0" 2>&1; }
mx_check "a deprecated version is still installable and the warning is shown" expect_output 'npm warn deprecated.*mx matrix deprecated' deprecated_install_warn
mx_check "dist-tag add" npm_run "npm dist-tag add ${PLAIN}@1.0.0 beta --registry ${URL_A}/"
mx_check "dist-tag ls lists the new tag" expect_output 'beta: 1\.0\.0' npm_run "npm dist-tag ls ${PLAIN} --registry ${URL_A}/"
mx_check "dist-tag rm" npm_run "npm dist-tag rm ${PLAIN} beta --registry ${URL_A}/"
no_beta() { ! npm_run "npm dist-tag ls ${PLAIN} --registry ${URL_A}/" | grep -q beta; }
mx_check "dist-tag ls no longer lists the tag" no_beta

# ---------------------------------------------------------------- owner add
owner_add() {
  local out
  out="$(npm_run "npm owner add kurra-matrix-someone ${PLAIN} --registry ${URL_A}/" 2>&1)" && { echo "owner add succeeded"; return 1; }
  printf '%s' "$out" | grep -qi 'not supported' || { echo "no unsupported message:"; printf '%s\n' "$out"; return 1; }
  npm_run "npm view ${PLAIN} versions --registry ${URL_A}/" | grep -q '1.0.0' || { echo "1.0.0 lost"; return 1; }
  npm_run "npm view ${PLAIN} versions --registry ${URL_A}/" | grep -q '1.1.0' || { echo "1.1.0 lost"; return 1; }
  same_tarball
}
mx_check "npm owner add prints the unsupported message and every version stays" owner_add

# The client stops at its user lookup, so the PUT it would send next
# ({_id,_rev,maintainers} to /<pkg>/-rev/<rev>) is replayed on the wire.
owner_put_wire() {
  local got
  got="$(mx_curl -o /dev/null -w '%{http_code}' -X PUT -H "Authorization: Bearer ${MX_TOKEN}" \
    -H 'Content-Type: application/json' \
    -d "{\"_id\":\"${PLAIN}\",\"_rev\":\"1-x\",\"maintainers\":[{\"name\":\"someone\",\"email\":\"s@example.com\"}]}" \
    "${URL_A}/${PLAIN}/-rev/1-x")"
  [ "$got" = 501 ] || { echo "metadata-only -rev PUT answered ${got}, expected 501"; return 1; }
  same_tarball
}
mx_check "the metadata-only -rev PUT of owner add is 501 and removes nothing" owner_put_wire

# ---------------------------------------------------------------- unpublish
mx_check "publish the package used for unpublish (1.0.0)" publish p-unp1 "$UNP" 1.0.0 "$URL_A"
mx_check "publish the package used for unpublish (1.1.0)" publish p-unp2 "$UNP" 1.1.0 "$URL_A"
mx_check "install 1.0.0 into a project and keep its lockfile" install c-pinned "$URL_A" "${UNP}@1.0.0"
publish_only_unpublish() { npm_pub "npm unpublish ${UNP}@1.0.0 --registry ${URL_A}/"; }
mx_check_fails "unpublish with a publish-only token is refused with the 403 body printed" 'npm:delete' publish_only_unpublish
still_installable() { CACHE=still-clean install c-still "$URL_A" "${UNP}@1.0.0" >/dev/null; }
mx_check "the version is still installable after the refused unpublish" still_installable
mx_check "unpublish with an npm:delete token succeeds" npm_run "npm unpublish ${UNP}@1.0.0 --registry ${URL_A}/"
no_unp_version() { ! npm_run "npm view ${UNP} versions --registry ${URL_A}/" | grep -q '1\.0\.0'; }
mx_check "the unpublished version is gone from the packument" no_unp_version
pinned_ci() { CACHE=$1 npm_run "cd c-pinned && rm -rf node_modules && npm ci --registry ${URL_A}/"; }
mx_check_fails "a pinned lockfile install of the unpublished version is a 404 on a clean cache" '404|E404' pinned_ci clean1
restore_unp() {
  local code
  code="$(mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"name\":\"${UNP}\",\"version\":\"1.0.0\",\"reason\":\"matrix\"}" \
    "${T}/registries/${REG_A}/npm/restore")"
  [ "$code" = 200 ] || { echo "restore answered ${code}"; return 1; }
}
mx_check "the admin restore route restores the version" restore_unp
mx_check "after the restore the pinned lockfile install works on a clean cache" pinned_ci clean2

# ------------------------------------------------- independent hosted names
mx_check "publish the same package name to hosted registry B (2.0.0)" publish p-plainb "$PLAIN" 2.0.0 "$URL_B"
independent() {
  local a b
  a="$(npm_run "npm view ${PLAIN} versions --json --registry ${URL_A}/")"
  b="$(npm_run "npm view ${PLAIN} versions --json --registry ${URL_B}/")"
  printf '%s' "$b" | jq -e '. == ["2.0.0"] or . == "2.0.0"' >/dev/null || { echo "B lists: $b"; return 1; }
  printf '%s' "$a" | jq -e 'index("1.0.0") != null and index("2.0.0") == null' >/dev/null || { echo "A lists: $a"; return 1; }
}
mx_check "the same name in two hosted registries is two independent packages" independent

# ------------------------------------------------------------------- mirror
mx_check "a mirror serves the upstream package" expect_output '1\.0\.0' npm_run "npm view ${UPSTREAM_PKG} version --registry ${URL_M}/"
mirror_install() { install_and_check c-mirror "$URL_M" "$UPSTREAM_PKG"; }
mx_check "npm install through the mirror (upstream integrity verified), resolved under /npm/<mirror>/" mirror_install
mirror_publish_refused() { publish p-mirror "$PLAIN" 3.0.0 "$URL_M"; }
mx_check_fails "the mirror refuses a publish" '405|E405|403|E403|not allowed|read-only' mirror_publish_refused

mx_check "publish a name the mirror's upstream also serves (override recorded) to registry B" publish p-shadow "$SHADOW" 1.0.0 "$URL_B"
shadow_403() {
  mx_status 403 -H "Authorization: Bearer ${MX_TOKEN}" "${URL_M}/${SHADOW}" || return 1
  mx_status 403 -H "Authorization: Bearer ${MX_TOKEN}" "${URL_M}/${SHADOW}/-/${SHADOW}-1.0.0.tgz"
}
mx_check "the mirror answers 403 for a name published to a hosted registry, packument and tarball" shadow_403
audit_shape() {
  local body
  body="$(mx_curl -f -X POST -H "Authorization: Bearer ${MX_TOKEN}" -H 'Content-Type: application/json' \
    -d "{\"${SHADOW}\":[\"1.0.0\"]}" "${URL_M}/-/npm/v1/security/advisories/bulk")" || return 1
  printf '%s' "$body" | jq -e '. == {}' >/dev/null || { echo "audit answered: $body"; return 1; }
  if fake_requests | grep -q "security.*${SHADOW}"; then
    echo "the hosted name was forwarded to the upstream's audit endpoint"
    return 1
  fi
}
mx_check "the mirror's audit route answers {} for the hosted name and does not forward it" audit_shape

# ------------------------------------------------------------------ npm 11
pub11() { mkpkg p-n11 "$N11" 1.0.0 && npm11 "cd p-n11 && npm publish --registry ${URL_A}/"; }
mx_check "npm 11: publish" pub11
install11() { fresh_consumer c-n11 && npm11 "cd c-n11 && npm install ${N11} --registry ${URL_A}/" && resolved_under c-n11 "$URL_A"; }
mx_check "npm 11: install, lockfile resolved is under /npm/<slug>/" install11
mx_check "npm 11: view" expect_output '1\.0\.0' npm11 "npm view ${N11} version --registry ${URL_A}/"
mx_check "npm 11: whoami" expect_output '.+' npm11 "npm whoami --registry ${URL_A}/"
mx_check "npm 11: ping" expect_output 'PONG' npm11 "npm ping --registry ${URL_A}/"
mx_check "npm 11: dist-tag add" npm11 "npm dist-tag add ${N11}@1.0.0 next --registry ${URL_A}/"
mx_check "npm 11: deprecate" npm11 "npm deprecate ${N11}@1.0.0 'n11 deprecated' --registry ${URL_A}/"

# -------------------------------------------------------------- oversize
mkdir -p "$WORK/p-big"
printf '{"name":"%s","version":"1.0.0"}\n' "$BIG" >"$WORK/p-big/package.json"
cp "$WORK/big.bin" "$WORK/p-big/blob.bin"
mx_check_fails "publish of a ~2 MiB package is rejected with 413" 'E413|413|too large|Payload' \
  npm_run "cd p-big && npm publish --registry ${URL_A}/"
mx_check "the rejected oversize package was not stored (404)" \
  mx_status 404 -H "Authorization: Bearer ${MX_TOKEN}" "${URL_A}/${BIG}"

# ================================================================ delivery mode
# Hosted registry A (PLAIN@1.1.0) and the mirror (UPSTREAM_PKG, cached by the
# install above). Proxy: the clients never touch storage. Redirect: kurra
# answers 307 to a presigned URL, the clients follow it with no Authorization.
mx_dlv_restore "$REG_A" "$REG_M"
DLV_TOOLS_OK=1
if [ ! -f "$NODETOOLS/node_modules/pnpm/bin/pnpm.cjs" ] || [ ! -f "$NODETOOLS/node_modules/@yarnpkg/cli-dist/bin/yarn.js" ]; then
  IMG="$NPM11_IMG" CACHE=tools npm_run "npm install --prefix /tools pnpm@9 @yarnpkg/cli-dist --registry https://registry.npmjs.org/ --loglevel=error" >/dev/null 2>&1 || DLV_TOOLS_OK=0
fi

# dl_loads CLIENT URL NAME EXPECTED: a real client installs NAME into an empty
# project with an empty cache and store, then node loads it (EXPECTED is what
# the package exports, empty to skip that check).
dl_loads() {
  local client="$1" url="$2" name="$3" d="d-$1-$RANDOM$RANDOM" c="dl$RANDOM$RANDOM" out
  fresh_consumer "$d"
  cp "$WORK/npmrc" "$WORK/$d/.npmrc"
  echo "always-auth=true" >>"$WORK/$d/.npmrc" # yarn 1 sends the token to a non-default registry only with it
  case "$client" in
    npm10) CACHE="$c" npm_run "cd $d && npm install $name --registry $url/" ;;
    npm11) IMG="$NPM11_IMG" CACHE="$c" npm_run "cd $d && npm install $name --registry $url/" ;;
    pnpm) IMG="$NPM11_IMG" CACHE="$c" npm_run "cd $d && node /tools/node_modules/pnpm/bin/pnpm.cjs add $name --registry $url/ --store-dir /work/store-$c" ;;
    yarn) CACHE="$c" npm_run "cd $d && yarn add $name --registry $url/ --cache-folder /work/yarn-$c --no-progress --non-interactive" ;;
    yarn4) touch "$WORK/$d/yarn.lock"
      IMG="$NPM11_IMG" CACHE="$c" npm_run "cd $d && YARN_ENABLE_TELEMETRY=0 YARN_NODE_LINKER=node-modules YARN_ENABLE_GLOBAL_CACHE=false YARN_NPM_ALWAYS_AUTH=true YARN_NPM_MINIMAL_AGE_GATE=0 YARN_NPM_REGISTRY_SERVER=$url/ YARN_NPM_AUTH_TOKEN=$MX_TOKEN node /tools/node_modules/@yarnpkg/cli-dist/bin/yarn.js add $name" ;;
  esac >/dev/null || return 1
  out="$(npm_run "cd $d && node -p \"require('${name}')\"")" || return 1
  [ -z "$4" ] || [ "$out" = "$4" ] || { echo "loaded '${out}', expected '${4}'"; return 1; }
}

DLV_PLAIN_TGZ="$(npm_run "npm view ${PLAIN}@1.1.0 dist.tarball --registry ${URL_A}/" 2>/dev/null || true)"
DLV_MIRROR_TGZ="$(npm_run "npm view ${UPSTREAM_PKG} dist.tarball --registry ${URL_M}/" 2>/dev/null || true)"
DLV_PLAIN_SHA="$(mx_curl -f -H "Authorization: Bearer ${MX_TOKEN}" "$DLV_PLAIN_TGZ" | mx_sha256)"
DLV_MIRROR_SHA="$(curl -sf "http://localhost:${FAKE_PORT}/${UPSTREAM_PKG}/-/${UPSTREAM_PKG}-1.0.0.tgz" | mx_sha256)"
dl_known() { [ -n "$DLV_PLAIN_TGZ" ] && [ -n "$DLV_MIRROR_TGZ" ] && [ -n "$DLV_PLAIN_SHA" ] && [ -n "$DLV_MIRROR_SHA" ]; }
mx_check "delivery: the tarball URLs and their reference hashes are known" dl_known
dl_sha_is() { [ "$(mx_sha256_url -H "Authorization: Bearer ${MX_TOKEN}" "$1")" = "$2" ] || { echo "bytes of $1 differ from $2"; return 1; }; }

DLV_CLIENTS=(npm10 npm11 pnpm yarn yarn4) # yarn is classic 1.x, yarn4 is Berry
dl_available() { case "$1" in pnpm | yarn4) [ "$DLV_TOOLS_OK" = 1 ] ;; *) true ;; esac; }
for c in "${DLV_CLIENTS[@]}"; do
  if ! dl_available "$c"; then
    mx_skip "delivery (${c}): proxy and redirect, hosted and mirror" "${c} could not be installed from the public registry"
    continue
  fi
  mx_check "delivery proxy: ${c} installs a hosted package, storage untouched" \
    mx_dlv_proxy "$REG_A" dl_loads "$c" "$URL_A" "$PLAIN" "${PLAIN}@1.1.0"
  mx_check "delivery proxy: ${c} installs through the mirror, storage untouched" \
    mx_dlv_proxy "$REG_M" dl_loads "$c" "$URL_M" "$UPSTREAM_PKG" ""
done

mx_check "delivery redirect: the hosted tarball answers 307 to storage" \
  mx_dlv_307 "$REG_A" -H "Authorization: Bearer ${MX_TOKEN}" "$DLV_PLAIN_TGZ"
mx_check "delivery redirect: the mirror's tarball answers 307 to storage" \
  mx_dlv_307 "$REG_M" -H "Authorization: Bearer ${MX_TOKEN}" "$DLV_MIRROR_TGZ"
dl_streams_and_401() {
  mx_expect_streamed -H "Authorization: Bearer ${MX_TOKEN}" "${URL_A}/${PLAIN}" && mx_status 401 "$DLV_PLAIN_TGZ"
}
mx_check "delivery redirect: the package document streams (200) and an unauthenticated tarball GET is 401, not a redirect" dl_streams_and_401
mx_check "delivery redirect: the hosted tarball's bytes through the redirect are what was published" \
  dl_sha_is "$DLV_PLAIN_TGZ" "$DLV_PLAIN_SHA"
mx_check "delivery redirect: the mirror's tarball's bytes through the redirect are the upstream's" \
  dl_sha_is "$DLV_MIRROR_TGZ" "$DLV_MIRROR_SHA"
# yarn 1 needs always-auth for a private registry and then sends its token to
# a redirect target too, so kurra streams to it whatever the delivery mode:
# with the registry on redirect it installs and storage is never contacted.
dl_yarn1_streamed() {
  mx_delivery "$1" redirect || return 1
  mx_storage_reset
  shift
  dl_loads "$@" || return 1
  mx_storage_untouched
}
for c in "${DLV_CLIENTS[@]}"; do
  dl_available "$c" || continue
  if [ "$c" = yarn ]; then
    mx_check "delivery redirect: yarn 1 installs a hosted package streamed by kurra, storage untouched" \
      dl_yarn1_streamed "$REG_A" "$c" "$URL_A" "$PLAIN" "${PLAIN}@1.1.0"
    mx_check "delivery redirect: yarn 1 installs through the mirror streamed by kurra, storage untouched" \
      dl_yarn1_streamed "$REG_M" "$c" "$URL_M" "$UPSTREAM_PKG" ""
    continue
  fi
  mx_check "delivery redirect: ${c} installs a hosted package from storage (integrity verified, no Authorization)" \
    mx_dlv_redirect "$REG_A" dl_loads "$c" "$URL_A" "$PLAIN" "${PLAIN}@1.1.0"
  mx_check "delivery redirect: ${c} installs through the mirror from storage (no Authorization)" \
    mx_dlv_redirect "$REG_M" dl_loads "$c" "$URL_M" "$UPSTREAM_PKG" ""
done

# ============================================================ blocked versions
# A manually blocked version stays in the console, its download is refused with
# 451, and the packument marks it deprecated and moves latest off it.
BLK="mxp${RUNID}-blk"
AUTH=(-H "Authorization: Bearer ${MX_TOKEN}")
mx_on_exit "mx_unblock npm true '${BLK}' 1.1.0"
publish p-blk1 "$BLK" 1.0.0 "$URL_A" >/dev/null 2>&1 || fail_setup "publish ${BLK}@1.0.0"
publish p-blk2 "$BLK" 1.1.0 "$URL_A" >/dev/null 2>&1 || fail_setup "publish ${BLK}@1.1.0"
blk_resolves() { # WANT: a caret range installs WANT
  install c-blk "$URL_A" "${BLK}@^1.0.0" >/dev/null || return 1
  [ "$(jq -r --arg n "$BLK" '.packages["node_modules/" + $n].version' "$WORK/c-blk/package-lock.json")" = "$1" ] \
    || { echo "locked $(jq -r --arg n "$BLK" '.packages["node_modules/" + $n].version' "$WORK/c-blk/package-lock.json"), expected $1"; return 1; }
}
mx_check "blocked: the range resolves to 1.1.0 before the block" blk_resolves 1.1.0
blk_set() { [ "$(mx_block npm true "$BLK" 1.1.0)" = 201 ]; }
blk_clear() { [ "$(mx_unblock npm true "$BLK" 1.1.0)" = 204 ]; }
mx_check "blocked: block 1.1.0" blk_set
blk_resolves_clean() { CACHE="blk$RANDOM$RANDOM" blk_resolves "$1"; }
mx_check "blocked: a range resolves to 1.0.0, not the blocked 1.1.0" blk_resolves_clean 1.0.0
blk_exact() { CACHE="blk$RANDOM$RANDOM" install c-blk-exact "$URL_A" "${BLK}@1.1.0"; }
mx_check_fails "blocked: an exact install of 1.1.0 is refused" '451|E451|blocked|unavailable' blk_exact
blk_tgz_451() {
  mx_status 451 "${AUTH[@]}" "${URL_A}/${BLK}/-/${BLK}-1.1.0.tgz" || return 1
  mx_curl "${AUTH[@]}" "${URL_A}/${BLK}/-/${BLK}-1.1.0.tgz" | grep -q "$MX_BLOCK_REASON" || { echo "451 body lacks the reason"; return 1; }
}
mx_check "blocked: the tarball download is 451 and the body carries the reason" blk_tgz_451
blk_packument() {
  packument "$URL_A" "$BLK" | jq -e --arg r "$MX_BLOCK_REASON" \
    '(.versions["1.1.0"].deprecated | tostring | contains($r)) and .["dist-tags"].latest == "1.0.0"' >/dev/null \
    || { packument "$URL_A" "$BLK" | jq -c '{latest: .["dist-tags"], dep: .versions["1.1.0"].deprecated}'; return 1; }
}
mx_check "blocked: the packument marks 1.1.0 deprecated with the reason and latest moves to 1.0.0" blk_packument
mx_check "blocked: an unqualified install gets 1.0.0" blk_resolves_clean 1.0.0
mx_check "blocked: unblock 1.1.0" blk_clear
mx_check "blocked: after the unblock the range resolves to 1.1.0 again" blk_resolves_clean 1.1.0

# The mirror's package is overridden apart from a hosted one; its only version
# is marked and latest is dropped.
mx_on_exit "mx_unblock npm false '${UPSTREAM_PKG}' 1.0.0"
mblk_set() { [ "$(mx_block npm false "$UPSTREAM_PKG" 1.0.0)" = 201 ]; }
mblk_clear() { [ "$(mx_unblock npm false "$UPSTREAM_PKG" 1.0.0)" = 204 ]; }
mblk_install() { CACHE="mblk$RANDOM$RANDOM" install c-mblk "$URL_M" "${UPSTREAM_PKG}${1:-}"; }
mx_check "blocked mirror: block the upstream package's 1.0.0" mblk_set
mblk_packument() {
  packument "$URL_M" "$UPSTREAM_PKG" | jq -e --arg r "$MX_BLOCK_REASON" \
    '(.versions["1.0.0"].deprecated | tostring | contains($r)) and (.["dist-tags"].latest? != "1.0.0")' >/dev/null \
    || { packument "$URL_M" "$UPSTREAM_PKG" | jq -c '{tags: .["dist-tags"], dep: .versions["1.0.0"].deprecated}'; return 1; }
}
mx_check "blocked mirror: the packument marks 1.0.0 deprecated with the reason and has no latest on it" mblk_packument
mblk_exact() {
  local out rc=0
  out="$(CACHE="mblk$RANDOM$RANDOM" install c-mblk-exact "$URL_M" "${UPSTREAM_PKG}@1.0.0" 2>&1)" || rc=$?
  printf '%s\n' "$out"
  return "$rc"
}
mx_check_fails "blocked mirror: an exact install of 1.0.0 is refused" '451|E451|blocked|unavailable' mblk_exact
mblk_tgz_451() {
  mx_status 451 "${AUTH[@]}" "${URL_M}/${UPSTREAM_PKG}/-/${UPSTREAM_PKG}-1.0.0.tgz" || return 1
  mx_curl "${AUTH[@]}" "${URL_M}/${UPSTREAM_PKG}/-/${UPSTREAM_PKG}-1.0.0.tgz" | grep -q "$MX_BLOCK_REASON" || { echo "451 body lacks the reason"; return 1; }
}
mx_check "blocked mirror: the tarball download is 451 and the body carries the reason" mblk_tgz_451
mx_check "blocked mirror: unblock 1.0.0" mblk_clear
mblk_resolves() {
  mblk_install >/dev/null || return 1
  [ "$(jq -r --arg n "$UPSTREAM_PKG" '.packages["node_modules/" + $n].version' "$WORK/c-mblk/package-lock.json")" = 1.0.0 ]
}
mx_check "blocked mirror: after the unblock the package installs through the mirror again" mblk_resolves

mx_finish
