#!/usr/bin/env bash
# Real Helm 4 and Helm 3 against kurra's classic Helm mirrors: path-addressed
# registries (/helm/<slug>/) that front a third-party index.yaml repository.
# The upstreams are throwaway fake repositories serving charts built here with
# helm package and helm repo index; nothing reaches an external registry. Each
# run creates its own mirrors (one with an upstream credential, one that merges
# pruned versions) and a hosted registry whose reservation the mirrors honour.
#   index: helm repo add, update, search and pull through a mirror; the served
#     index lists the charts with URLs under the registry and none of the
#     upstream's (relative and absolute upstream URLs alike)
#   cache: a second pull, from another client, is answered from the bucket
#     without asking the upstream for the chart again; a provenance file is
#     fetched next to the chart
#   credentials: a mirror with an upstream credential sends it to the upstream
#     and only that, never the client's own token; one without a credential
#     is refused by that upstream and answers 502
#   integrity: a chart whose bytes differ from the index's digest is refused and
#     not cached; an index entry with no digest is served, without kurra
#     inventing one
#   pruned versions: after the upstream drops a version from its index the
#     default mirror stops listing it and a merging mirror keeps listing it;
#     both still serve the cached chart
#   reservations: a chart name a hosted registry reserves is absent from the
#     index and refused (403) on its download, cached copies included; a
#     neighbouring name is served
#   permissions: a wrong token is refused, and a mirror takes no uploads (405)
#   outage (last, the upstream stays down): helm repo update still works, marked
#     stale, and cached charts still pull
# The mirrors and the hosted registry are removed on exit, and the isolated
# stack afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

HELM4_IMG="${MX_HELM4_IMAGE:-alpine/helm:4.3.0}"
HELM3_IMG="${MX_HELM3_IMAGE:-alpine/helm:3.17.3}"
PY_IMG="python:3-alpine"
mx_pull "$HELM4_IMG"
mx_pull "$HELM3_IMG"
mx_pull "$PY_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
CRED_USER="matrix"
CRED_PASS="matrix-upstream-secret"
CRED_AUTH="Basic $(printf '%s:%s' "$CRED_USER" "$CRED_PASS" | base64 | tr -d '\n')"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# helm V NAME ARGS...: Helm major version V (3 or 4) with its own configuration
# and cache (named NAME) under the shared work directory.
helm() {
  local v="$1" name="$2" img="$HELM4_IMG"
  shift 2
  [ "$v" = 3 ] && img="$HELM3_IMG"
  mkdir -p "${WORK}/home-${v}-${name}"
  MX_ARGS=(-u "$(id -u):$(id -g)" -v "${WORK}:/work" -w /work -e "HOME=/work/home-${v}-${name}")
  mx_client "helm${v}${name}" "$img" "$@"
}
sha_of() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'; }

# ---------------------------------------------------------------- fixtures
CH="mxm${RUNID}"          # the chart most checks use
CHN="mxm${RUNID}n"        # its neighbour: a name that only resembles the reserved one
CHU="mxm${RUNID}u"        # a chart nothing pulls until the upstream is down
RESCH="mxres${RUNID}-db"  # a chart a hosted registry reserves
BADCH="mxbad${RUNID}"
NODIG="mxnd${RUNID}"
SM="mx-hm-m-${RUNID}"     # mirror of the plain upstream
SG="mx-hm-g-${RUNID}"     # mirror of the plain upstream that merges pruned versions
SC="mx-hm-c-${RUNID}"     # mirror of the credentialed upstream, with a credential
SN="mx-hm-n-${RUNID}"     # mirror of the credentialed upstream, without one
SB="mx-hm-b-${RUNID}"     # mirror of the upstream whose chart does not match its digest
SD="mx-hm-d-${RUNID}"     # mirror of the upstream whose index has no digests
SH="mx-hm-h-${RUNID}"     # hosted registry that reserves a prefix

mkchart() { # NAME VERSION [SALT]
  local dir="${WORK}/charts/$1"
  mkdir -p "${dir}/templates"
  printf 'apiVersion: v2\nname: %s\nversion: %s\ndescription: matrix chart\n' "$1" "$2" >"${dir}/Chart.yaml"
  printf 'salt: "%s"\n' "${3:-none}" >"${dir}/values.yaml"
  printf 'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-%s\ndata:\n  salt: {{ .Values.salt | quote }}\n' "$1" >"${dir}/templates/cm.yaml"
}
package() { helm 4 pkg package "/work/charts/$1" -d "/work/$2"; } # CHART OUTDIR
mkdir -p "${WORK}/up-plain" "${WORK}/up-cred" "${WORK}/up-bad" "${WORK}/up-nodig" "${WORK}/pull"

mkchart "$CH" 1.0.0 one
package "$CH" up-plain >/dev/null || fail_setup "helm package"
cp "${WORK}/up-plain/${CH}-1.0.0.tgz" "${WORK}/up-cred/"
mkchart "$CH" 1.1.0 two
package "$CH" up-plain >/dev/null || fail_setup "helm package"
mkchart "$RESCH" 1.0.0 res
package "$RESCH" up-plain >/dev/null || fail_setup "helm package"
mkchart "$CHN" 1.0.0 neighbour
package "$CHN" up-plain >/dev/null || fail_setup "helm package"
mkchart "$CHU" 1.0.0 uncached
package "$CHU" up-plain >/dev/null || fail_setup "helm package"
mkchart "$BADCH" 1.0.0 genuine
package "$BADCH" up-bad >/dev/null || fail_setup "helm package"
mkchart "$NODIG" 1.0.0 nodigest
package "$NODIG" up-nodig >/dev/null || fail_setup "helm package"
# A provenance file as the repository would serve it. kurra passes it on; only
# the client could verify it.
printf -- '-----BEGIN PGP SIGNED MESSAGE-----\nmatrix provenance\n' >"${WORK}/up-plain/${CH}-1.1.0.tgz.prov"

start_fake() { # NAME DIR [USER:PASSWORD] -> host port
  local ct="kurra-matrix-fakehelm-$1-${MX_RUN}"
  docker run -d --name "$ct" --label "kurra-matrix=${MX_RUN}" -p 8080 \
    -v "${PWD}/tests/scripts/matrix/files/fake-helm-repo.py:/fake.py:ro" -v "${WORK}/$2:/srv:ro" \
    "$PY_IMG" python /fake.py 8080 /srv ${3:+"$3"} >/dev/null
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
PORT_PLAIN="$(start_fake plain up-plain)"
PORT_CRED="$(start_fake cred up-cred "${CRED_USER}:${CRED_PASS}")"
PORT_BAD="$(start_fake bad up-bad)"
PORT_NODIG="$(start_fake nodig up-nodig)"
for p in "$PORT_PLAIN" "$PORT_CRED" "$PORT_BAD" "$PORT_NODIG"; do
  wait_fake "$p" || fail_setup "a fake repository did not start"
done
URL_PLAIN="http://host.docker.internal:${PORT_PLAIN}"
URL_CRED="http://host.docker.internal:${PORT_CRED}"
URL_BAD="http://host.docker.internal:${PORT_BAD}"
URL_NODIG="http://host.docker.internal:${PORT_NODIG}"

# The indexes: relative URLs on the plain upstream, absolute ones elsewhere.
helm 4 idx repo index /work/up-plain >/dev/null || fail_setup "helm repo index"
helm 4 idx repo index /work/up-cred --url "$URL_CRED" >/dev/null || fail_setup "helm repo index"
helm 4 idx repo index /work/up-bad --url "$URL_BAD" >/dev/null || fail_setup "helm repo index"
helm 4 idx repo index /work/up-nodig --url "$URL_NODIG" >/dev/null || fail_setup "helm repo index"
# The bad upstream's chart is replaced after its index was made, so its digest no
# longer matches the bytes. The last upstream's index has its digests stripped.
cp "${WORK}/up-bad/${BADCH}-1.0.0.tgz" "${WORK}/${BADCH}-genuine.tgz"
mkchart "$BADCH" 1.0.0 tampered
package "$BADCH" up-bad >/dev/null || fail_setup "helm package"
grep -v '^    digest:' "${WORK}/up-nodig/index.yaml" >"${WORK}/index-nodigest.yaml"
cp "${WORK}/index-nodigest.yaml" "${WORK}/up-nodig/index.yaml"

# ---------------------------------------------------------------- registries
create_registry() { # BODY -> id
  local id
  id="$(mx_api -X POST -d "$1" "${T}/registries" | jq -r '.id // empty')"
  [ -n "$id" ] || fail_setup "could not create registry: $1"
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  echo "$id"
}
mirror() { create_registry "{\"ecosystem\":\"helm\",\"kind\":\"mirror\",\"slug\":\"$1\",\"upstream_url\":\"$2\"${3:+,$3}}"; } # SLUG URL [EXTRA_JSON_FIELDS]
CRED="$(mx_api -X POST -d "{\"name\":\"mx-hm-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"${CRED_USER}\",\"secret\":\"${CRED_PASS}\",\"allowed_upstreams\":[\"${URL_CRED}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"
mirror "$SM" "$URL_PLAIN" >/dev/null
mirror "$SG" "$URL_PLAIN" '"settings":{"merge_pruned_versions":true}' >/dev/null
mirror "$SC" "$URL_CRED" "\"upstream_credential_id\":\"${CRED}\"" >/dev/null
mirror "$SN" "$URL_CRED" >/dev/null
mirror "$SB" "$URL_BAD" >/dev/null
mirror "$SD" "$URL_NODIG" >/dev/null
REG_H="$(create_registry "{\"ecosystem\":\"helm\",\"kind\":\"hosted\",\"slug\":\"${SH}\"}")"

murl() { echo "${MX_BASE}/helm/$1"; } # SLUG
authed() { mx_curl -f -u "x:${MX_TOKEN}" "$@"; }
http() { mx_status "$1" -u "x:${MX_TOKEN}" "${@:2}"; } # EXPECTED CURL_ARGS...
expect_output() { # REGEX CMD...: CMD must succeed and print a match
  local re="$1" out
  shift
  out="$("$@" 2>&1)" || { printf '%s\n' "$out"; return 1; }
  printf '%s' "$out" | grep -Eqi "$re" || { echo "output did not match /${re}/:"; printf '%s\n' "$out"; return 1; }
}
upstream_gets() { # PORT PATH -> how many times the fake served GET PATH
  curl -sf "http://localhost:$1/__requests" | jq -r --arg p "$2" '[.[] | select(startswith("GET " + $p + " "))] | length'
}
upstream_auths() { curl -sf "http://localhost:$1/__auths"; } # PORT

# ----------------------------------------------------------------- clients
mx_check "Helm 4 client" expect_output '^v4\.' helm 4 a version --short
mx_check "Helm 3 client" expect_output '^v3\.' helm 3 a version --short
registries_listed() {
  mx_api "${T}/registries?limit=200" | jq -e --arg m "$SM" --arg h "$SH" '
    [.data[] | select(.ecosystem == "helm") | {key: .slug, value: .kind}] | from_entries
    | .[$m] == "mirror" and .[$h] == "hosted"' >/dev/null
}
mx_check "the classic mirrors and the hosted registry exist through the admin API" registries_listed
classic_addressing() {
  mx_api "${T}/registries?limit=200" | jq -e --arg m "$SM" '.data[] | select(.slug == $m) | .addressing == "path"' >/dev/null
}
mx_check "a Helm mirror without the oci setting is path-addressed" classic_addressing

# ------------------------------------------------------------ index and pull
for V in 4 3; do
  add_update() {
    helm "$V" a repo add "r${V}" "$(murl "$SM")" --username x --password "$MX_TOKEN" &&
      helm "$V" a repo update
  }
  mx_check "Helm ${V}: helm repo add and update read the mirror's index" add_update
  search() {
    helm "$V" a search repo "r${V}/${CH}" --versions -o json |
      jq -e --arg n "r${V}/${CH}" '[.[] | select(.name == $n) | .version] | sort == ["1.0.0", "1.1.0"]' >/dev/null
  }
  mx_check "Helm ${V}: helm search repo lists both versions of the chart" search
  pull() {
    rm -rf "${WORK}/pull/m${V}" && mkdir -p "${WORK}/pull/m${V}"
    helm "$V" a pull "r${V}/${CH}" --version 1.0.0 -d "/work/pull/m${V}" || return 1
    [ "$(sha_of "${WORK}/pull/m${V}/${CH}-1.0.0.tgz")" = "$(sha_of "${WORK}/up-plain/${CH}-1.0.0.tgz")" ] ||
      { echo "the pulled chart differs from the upstream's"; return 1; }
  }
  mx_check "Helm ${V}: helm pull through the mirror returns the upstream's chart byte for byte" pull
  render() { helm "$V" a template rel "/work/pull/m${V}/${CH}-1.0.0.tgz" | grep -q 'salt: "one"'; }
  mx_check "Helm ${V}: the pulled chart renders" render
done
index_rewritten() {
  local idx
  idx="$(authed "$(murl "$SM")/index.yaml")"
  printf '%s' "$idx" | grep -q "charts/${CH}/${CH}-1.0.0.tgz" || { echo "no route in the index"; return 1; }
  ! printf '%s' "$idx" | grep -q 'host.docker.internal' || { echo "an upstream address in the index"; return 1; }
}
mx_check "the served index points every chart at the mirror and shows none of the upstream" index_rewritten
chart_fetched_once() {
  local n
  n="$(upstream_gets "$PORT_PLAIN" "/${CH}-1.0.0.tgz")"
  [ "$n" = 1 ] || { echo "the upstream served the chart ${n} times for two clients, want 1"; return 1; }
}
mx_check "the second client's pull is answered from the bucket, not the upstream" chart_fetched_once
absolute_urls() {
  helm 4 c repo add "rc" "$(murl "$SC")" --username x --password "$MX_TOKEN" >/dev/null &&
    helm 4 c repo update >/dev/null &&
    rm -rf "${WORK}/pull/c4" && mkdir -p "${WORK}/pull/c4" &&
    helm 4 c pull "rc/${CH}" --version 1.0.0 -d /work/pull/c4 &&
    [ "$(sha_of "${WORK}/pull/c4/${CH}-1.0.0.tgz")" = "$(sha_of "${WORK}/up-cred/${CH}-1.0.0.tgz")" ]
}
mx_check "an upstream whose index lists absolute URLs on its own host is mirrored too" absolute_urls

prov_pulled() {
  rm -rf "${WORK}/pull/prov" && mkdir -p "${WORK}/pull/prov"
  helm 4 a pull "r4/${CH}" --version 1.1.0 --prov -d /work/pull/prov || return 1
  cmp -s "${WORK}/pull/prov/${CH}-1.1.0.tgz.prov" "${WORK}/up-plain/${CH}-1.1.0.tgz.prov"
}
mx_check "helm pull --prov fetches the provenance file next to the chart, as the upstream serves it" prov_pulled
no_provenance() {
  rm -rf "${WORK}/pull/prov0" && mkdir -p "${WORK}/pull/prov0"
  helm 4 a pull "r4/${CH}" --version 1.0.0 --prov -d /work/pull/prov0 2>&1
}
mx_check "a chart whose upstream has no provenance file gets Helm's 404 warning, and the chart still downloads" \
  expect_output 'verification not found.*404' no_provenance
mx_check "the chart downloaded in spite of the missing provenance file" test -s "${WORK}/pull/prov0/${CH}-1.0.0.tgz"

# ------------------------------------------------------------ credentials
credential_sent() {
  [ "$(upstream_auths "$PORT_CRED" | jq -r 'length')" = 1 ] || { echo "auths: $(upstream_auths "$PORT_CRED")"; return 1; }
  [ "$(upstream_auths "$PORT_CRED" | jq -r '.[0]')" = "$CRED_AUTH" ] || { echo "auths: $(upstream_auths "$PORT_CRED")"; return 1; }
}
mx_check "the credentialed mirror sent the upstream its credential, and only that: never the client's token" credential_sent
no_credential() {
  helm 4 n repo add "rn" "$(murl "$SN")" --username x --password "$MX_TOKEN" 2>&1 && helm 4 n repo update 2>&1
}
mx_check_fails "a mirror without the credential the upstream needs answers 502" '502|bad gateway' no_credential
mx_check "the upstream's refusal is not relayed as a token problem" http 502 "$(murl "$SN")/index.yaml"

# ---------------------------------------------------------------- integrity
bad_digest() {
  helm 4 b repo add "rb" "$(murl "$SB")" --username x --password "$MX_TOKEN" >/dev/null &&
    helm 4 b repo update >/dev/null &&
    rm -rf "${WORK}/pull/b" && mkdir -p "${WORK}/pull/b" &&
    helm 4 b pull "rb/${BADCH}" --version 1.0.0 -d /work/pull/b 2>&1
}
mx_check_fails "a chart whose bytes do not match the index's digest is refused (502)" '502|bad gateway|integrity' bad_digest
repaired_upstream() {
  cp "${WORK}/${BADCH}-genuine.tgz" "${WORK}/up-bad/${BADCH}-1.0.0.tgz"
  rm -rf "${WORK}/pull/b2" && mkdir -p "${WORK}/pull/b2"
  helm 4 b pull "rb/${BADCH}" --version 1.0.0 -d /work/pull/b2 &&
    cmp -s "${WORK}/pull/b2/${BADCH}-1.0.0.tgz" "${WORK}/${BADCH}-genuine.tgz"
}
mx_check "nothing was cached for the refused chart: once the upstream serves the right bytes it pulls" repaired_upstream
no_digest() {
  local idx
  idx="$(authed "$(murl "$SD")/index.yaml")"
  ! printf '%s' "$idx" | grep -q 'digest:' || { echo "a digest in the index"; return 1; }
  helm 4 d repo add "rd" "$(murl "$SD")" --username x --password "$MX_TOKEN" >/dev/null &&
    helm 4 d repo update >/dev/null &&
    rm -rf "${WORK}/pull/d" && mkdir -p "${WORK}/pull/d" &&
    helm 4 d pull "rd/${NODIG}" --version 1.0.0 -d /work/pull/d &&
    cmp -s "${WORK}/pull/d/${NODIG}-1.0.0.tgz" "${WORK}/up-nodig/${NODIG}-1.0.0.tgz"
}
mx_check "an index entry with no digest is served and pulled, and kurra adds no digest" no_digest

# ---------------------------------------------------------- pruned versions
pull_via() { # SLUG VERSION OUTDIR: helm pull of $CH through the mirror (Helm 4)
  rm -rf "${WORK}/pull/$3" && mkdir -p "${WORK}/pull/$3"
  helm 4 g repo add "rg-$1" "$(murl "$1")" --username x --password "$MX_TOKEN" >/dev/null &&
    helm 4 g repo update >/dev/null &&
    helm 4 g pull "rg-$1/${CH}" --version "$2" -d "/work/pull/$3"
}
cache_before_prune() { pull_via "$SM" 1.0.0 pm && pull_via "$SG" 1.0.0 pg; }
mx_check "the default and the merging mirror pull 1.0.0 while the upstream lists it" cache_before_prune
prune_upstream() {
  mv "${WORK}/up-plain/${CH}-1.0.0.tgz" "${WORK}/${CH}-1.0.0.pruned"
  helm 4 idx repo index /work/up-plain >/dev/null || return 1
  mv "${WORK}/${CH}-1.0.0.pruned" "${WORK}/up-plain/${CH}-1.0.0.tgz"
}
mx_check "the upstream drops 1.0.0 from its index" prune_upstream
listed_versions() { # SLUG: the versions of $CH the mirror's index lists
  authed "$(murl "$1")/index.yaml" |
    awk -v ch="$CH" '/^ *(- )?name: / {n = $NF} /^ *(- )?version: / {if (n == ch) print $NF}' | sort | tr '\n' ' '
}
default_hides_pruned() {
  local v
  v="$(listed_versions "$SM")"
  [ "$v" = "1.1.0 " ] || { echo "versions: ${v}"; return 1; }
}
mx_check "the default mirror lists exactly what the upstream lists: 1.0.0 is gone" default_hides_pruned
merging_keeps_pruned() {
  local v
  v="$(listed_versions "$SG")"
  [ "$v" = "1.0.0 1.1.0 " ] || { echo "versions: ${v}"; return 1; }
}
mx_check "the merging mirror still lists the cached 1.0.0" merging_keeps_pruned
pinned_pull() { pull_via "$SG" 1.0.0 pg2; }
mx_check "a pinned dependency on 1.0.0 still resolves through the merging mirror" pinned_pull
mx_check "the default mirror still serves the cached 1.0.0 by its route, though its index no longer lists it" \
  http 200 "$(murl "$SM")/charts/${CH}/${CH}-1.0.0.tgz"
audit_recorded() {
  mx_api "${T}/audit-events?limit=200" | jq -e '[.data[]? | select(.action == "registry.merge_pruned_versions")] | length >= 1' >/dev/null
}
mx_check "creating the merging mirror was audited" audit_recorded

# ------------------------------------------------------------- reservations
reserve() { mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$1\"}" "${T}/registries/${REG_H}/reservations"; }
reserved_cached_first() {
  rm -rf "${WORK}/pull/res" && mkdir -p "${WORK}/pull/res"
  helm 4 a repo update >/dev/null && helm 4 a pull "r4/${RESCH}" --version 1.0.0 -d /work/pull/res
}
mx_check "the chart to be reserved is cached through the mirror first" reserved_cached_first
reserved() { [ "$(reserve "mxres${RUNID}-")" = 201 ]; }
mx_check "a hosted registry reserves the prefix mxres${RUNID}-" reserved
reserved_hidden() {
  local idx
  idx="$(authed "$(murl "$SM")/index.yaml")"
  ! printf '%s' "$idx" | grep -q "$RESCH" || { echo "the reserved chart is listed"; return 1; }
  printf '%s' "$idx" | grep -q "$CHN" || { echo "the neighbouring chart is missing"; return 1; }
}
mx_check "the reserved chart is absent from the index and its neighbour is listed" reserved_hidden
mx_check "the reserved chart's download is 403, though a copy is cached" http 403 "$(murl "$SM")/charts/${RESCH}/${RESCH}-1.0.0.tgz"
mx_check "the neighbouring chart is served" http 200 "$(murl "$SM")/charts/${CHN}/${CHN}-1.0.0.tgz"
reserved_not_found() {
  helm 4 a repo update >/dev/null && helm 4 a pull "r4/${RESCH}" --version 1.0.0 -d /work/pull/res 2>&1
}
mx_check_fails "helm pull of the reserved chart finds nothing" 'not found|no chart' reserved_not_found

# -------------------------------------------------------------- permissions
wrong_token() { helm 4 w repo add "rw" "$(murl "$SM")" --username x --password not-a-token 2>&1; }
mx_check_fails "a wrong token is refused" '401|unauthorized' wrong_token
mx_check "a mirror takes no ChartMuseum upload (405)" http 405 -X POST "$(murl "$SM")/api/charts"
mx_check "a mirror takes no delete (405)" http 405 -X DELETE "$(murl "$SM")/api/charts/${CH}/1.1.0"

# ============================================================ blocked versions
# Helm is pulled by digest as readily as by tag, so the API takes a manual
# block on a mirrored chart for the whole name only: a block on one version is
# refused and the mirror's index keeps listing both versions.
mx_on_exit "mx_unblock helm false '${CH}' 1.1.0"
version_block_refused() {
  local got
  got="$(mx_block helm false "$CH" 1.1.0)"
  [ "$got" = 422 ] || { echo "blocking one version of a mirrored chart answered ${got}, expected 422"; return 1; }
}
mx_check "a block on one version of a mirrored chart is refused (422: whole-name only)" version_block_refused
index_unchanged() {
  local v
  v="$(listed_versions "$SG")"
  [ "$v" = "1.0.0 1.1.0 " ] || { echo "versions: ${v}"; return 1; }
}
mx_check "the merging mirror's index still lists both versions" index_unchanged
mx_check "the refused block left the chart downloadable" http 200 "$(murl "$SG")/charts/${CH}/${CH}-1.1.0.tgz"

# ================================================================ delivery mode
# A classic chart repository is proxy only (Helm sends its credentials again to
# a redirect target and doesn't check a chart's digest): the API refuses
# redirect on the mirror, and with the tenant set to redirect the chart, cached
# by the pulls above, still streams through kurra.
REG_M="$(mx_registry_id mirror helm "$SM")"
mx_dlv_tenant_init
dlv_pull_mirror() {
  local v="$1" dir="pull/dlv$1$RANDOM"
  mkdir -p "${WORK}/${dir}"
  # 1.1.0: the pruned-versions checks above drop 1.0.0 from the upstream index.
  helm "$v" a pull "r${v}/${CH}" --version 1.1.0 -d "/work/${dir}" || return 1
  [ "$(sha_of "${WORK}/${dir}/${CH}-1.1.0.tgz")" = "$(sha_of "${WORK}/up-plain/${CH}-1.1.0.tgz")" ] ||
    { echo "the pulled chart differs from the upstream's"; return 1; }
}
for V in 4 3; do
  mx_check "delivery: Helm ${V} pulls through the classic mirror with redirect refused and the tenant set to redirect, storage untouched" \
    mx_dlv_proxy_only "$REG_M" dlv_pull_mirror "$V"
done
mx_dlv_tenant_reset

# ------------------------------------------------------------------- outage
stale_index() {
  curl -sf -X POST "http://localhost:${PORT_PLAIN}/__down" >/dev/null || return 1
  helm 4 a repo update 2>&1 | grep -qi 'successfully got an update' || { echo "helm repo update failed with the upstream down"; return 1; }
  [ "$(mx_header x-kurra-stale -u "x:${MX_TOKEN}" "$(murl "$SM")/index.yaml")" = true ] || { echo "no X-Kurra-Stale header"; return 1; }
}
mx_check "with the upstream down helm repo update still works and the index is marked stale" stale_index
cached_while_down() {
  rm -rf "${WORK}/pull/down" && mkdir -p "${WORK}/pull/down"
  helm 4 a pull "r4/${CH}" --version 1.1.0 -d /work/pull/down &&
    cmp -s "${WORK}/pull/down/${CH}-1.1.0.tgz" "${WORK}/up-plain/${CH}-1.1.0.tgz"
}
mx_check "a cached chart still pulls while the upstream is down" cached_while_down
uncached_while_down() { helm 4 a pull "r4/${CHU}" --version 1.0.0 -d /work/pull/down 2>&1; }
mx_check_fails "a chart that was never cached fails while the upstream is down" '502|503|429|bad gateway|unavailable|rate limit' uncached_while_down

mx_finish
