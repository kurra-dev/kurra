#!/usr/bin/env bash
# Real Helm 4 and Helm 3 against kurra's hosted Helm registries. A registry with
# settings.oci is addressed by hostname (<slug>.kurra.test on the registry
# listener) for `helm registry login`, `helm push` and `helm pull oci://`, and
# its classic chart repository is at /helm/<slug>/ on the API host for `helm repo
# add`, `update`, `search`, `pull` and `template`; a registry without settings.oci
# is a path-addressed classic repository only. Each run creates three hosted
# registries and mints a reader token; nothing reaches an external registry.
#   login: the registry host's own bearer challenge; a wrong password is refused
#   OCI and classic, one set of charts: a chart pushed with helm push is in the
#     repository index at once and `helm pull`s byte for byte through either
#     view; a chart uploaded with the ChartMuseum API is pulled with helm pull
#     oci://; a version with build metadata (a plus sign, pushed under an
#     underscore tag) round trips; the index digest is the archive's sha256;
#     `helm pull --prov` fetches the provenance file next to the chart
#   rules: pushing the same chart again (a new manifest of the same content) is
#     accepted; other content for a published version is refused (409) over OCI
#     and the upload; a chart pushed without provenance can gain it and then
#     cannot lose it; a chart name lives in one repository of a registry; the
#     classic upload refuses names that are not valid OCI repository names (422)
#   registries: strict mode refuses a chart no reservation covers until a prefix
#     is reserved (Helm 4 prints the registry's reason, Helm 3 only the 403); a
#     reserved prefix covers other charts that start with it under any
#     repository path and the classic upload is held to it too; the prefix cannot
#     be reserved by another registry; the ever-hosted record has the published
#     name and not the refused one and a release needs confirmation while
#     versions remain; the same chart in two registries is independent; a
#     path-addressed registry serves the classic repository alone
#   removal: deleting a tag over OCI, the ChartMuseum DELETE and the admin route
#     remove the version at once from the index, the downloads and the pulls,
#     the version cannot be pushed again until the administrator restores it,
#     and a restore brings it back; a registry removed stops serving
#   permissions: a reader token reads and cannot publish (OCI, ChartMuseum,
#     admin)
#   limits: an oversize chart is refused (413) over helm push and the upload
# Helm 4 caches downloaded charts and serves them without asking the registry
# after a removal, so no check pulls a removed chart through a client that
# already holds it. The registries are removed on exit and the isolated stack
# afterwards. Verifying a provenance file against a keyring is the client's job
# and is not run here.
#
# The registry hostnames have to resolve to this machine and the certificates to
# be trusted, so the clients run in containers with --add-host and a CA bundle of
# the API host's certificate and the stack's wildcard certificate.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

HELM4_IMG="${MX_HELM4_IMAGE:-alpine/helm:4.3.0}"
HELM3_IMG="${MX_HELM3_IMAGE:-alpine/helm:3.17.3}"
mx_pull "$HELM4_IMG"
mx_pull "$HELM3_IMG"
mx_init

HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
REGCA="${MX_CA_BUNDLE}" # the registry listener's certificate and the storage proxy's
if [ ! -f "$REGCA" ]; then
  echo "no registry certificate at ${REGCA}: run 'make test-clients-stack-up'" >&2
  exit 2
fi

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
SA="mxha${RUNID}"
SB="mxhb${RUNID}"
SC="mxhc${RUNID}"
# Chart names, unique per run.
WEB="mxweb${RUNID}"
APPC="mxapp${RUNID}"
RES="mxres${RUNID}"
STRICT="mxstr${RUNID}"
BIG="mxbig${RUNID}"
BLK="mxblk${RUNID}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

create_registry() { # BODY ID_VAR HOST_VAR
  local out id host
  out="$(mx_api -X POST -d "$1" "${T}/registries")"
  id="$(printf '%s' "$out" | jq -r '.id // empty')"
  host="$(printf '%s' "$out" | jq -r '.hostname // empty')"
  if [ -z "$id" ]; then
    fail_setup "creating a registry answered: ${out} (the stack needs KURRA_REGISTRY_BASE_DOMAIN: make test-clients-stack-up)"
  fi
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  printf -v "$2" '%s' "$id"
  printf -v "$3" '%s' "$host"
}

REG_A="" HA="" REG_B="" HB="" REG_C="" HC=""
create_registry "{\"ecosystem\":\"helm\",\"kind\":\"hosted\",\"slug\":\"${SA}\",\"settings\":{\"oci\":true}}" REG_A HA
create_registry "{\"ecosystem\":\"helm\",\"kind\":\"hosted\",\"slug\":\"${SB}\",\"settings\":{\"oci\":true}}" REG_B HB
create_registry "{\"ecosystem\":\"helm\",\"kind\":\"hosted\",\"slug\":\"${SC}\"}" REG_C HC
[ -n "$HA" ] && [ -n "$HB" ] || fail_setup "an OCI Helm registry has no hostname"

admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
reserve() { admin POST "${T}/registries/$1/reservations" "{\"pattern\":\"$2\"}"; } # REGISTRY PREFIX -> status
# Registries A and C take any chart name; B is strict with nothing reserved.
[ "$(admin PATCH "${T}/registries/${REG_A}" '{"strict_mode":false}')" = 200 ] || fail_setup "turning strict mode off on ${SA}"
[ "$(admin PATCH "${T}/registries/${REG_C}" '{"strict_mode":false}')" = 200 ] || fail_setup "turning strict mode off on ${SC}"

PA="${HA}:${HOSTREG_PORT}"
PB="${HB}:${HOSTREG_PORT}"
CLASSIC="https://localhost:8080/helm" # as the clients in the holder's namespace see it
CH="${MX_HOST_BASE}/helm"             # as this machine sees it
echo "setup: hosted ${PA}, ${PB}; classic only ${SC}"

RO="$(mx_mint_token "kurra-matrix-ro-${MX_RUN}" pull)"
RO_TOKEN="$(printf '%s' "$RO" | jq -r '.plaintext // empty')"
RO_ID="$(printf '%s' "$RO" | jq -r '.sp // empty')"
[ -n "$RO_TOKEN" ] || fail_setup "could not mint a reader token"
mx_on_exit "mx_drop_principal ${RO_ID}"

# ----------------------------------------------------------------- clients
# The clients trust the API host's certificate and the registry listener's.
cat "${MX_ROOT}/deploy/dev-tls/cert.pem" "$REGCA" >"${WORK}/ca.pem"
HELM_NS="kurra-matrix-helmns-${MX_RUN}"
docker run -d --name "$HELM_NS" --label "kurra-matrix=${MX_RUN}" \
  --add-host "${HA}:host-gateway" --add-host "${HB}:host-gateway" --add-host host.docker.internal:host-gateway \
  --entrypoint sh alpine/socat -c '
    socat TCP-LISTEN:8080,fork,reuseaddr TCP:host.docker.internal:'"${MX_HOST_API}"' &
    socat TCP-LISTEN:9000,fork,reuseaddr TCP:host.docker.internal:9000 &
    socat TCP-LISTEN:443,fork,reuseaddr TCP:host.docker.internal:'"${MX_PORT_STORAGE}"' &
    wait' >/dev/null || fail_setup "could not start the network holder"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  docker exec "$HELM_NS" sh -c 'nc -z 127.0.0.1 8080' 2>/dev/null && break
  sleep 0.5
done

# helm V NAME ARGS...: Helm major version V (3 or 4) with its own configuration
# and cache (named NAME) under the shared work directory.
helm() {
  local v="$1" name="$2" img="$HELM4_IMG"
  shift 2
  [ "$v" = 3 ] && img="$HELM3_IMG"
  mkdir -p "${WORK}/home-${v}-${name}"
  docker run --rm --label "kurra-matrix=${MX_RUN}" --network "container:${HELM_NS}" \
    -v "${WORK}:/work" -v "${WORK}/ca.pem:/ca.pem:ro" -e SSL_CERT_FILE=/ca.pem \
    -e "HOME=/work/home-${v}-${name}" -w /work "$img" "$@"
}
# hc HOST ARGS...: curl from this machine with the registry hostname pointed at it.
hc() {
  local host="$1"
  shift
  curl -sS --cacert "$REGCA" --resolve "${host}:${HOSTREG_PORT}:127.0.0.1" "$@"
}
hstatus() { # HOST EXPECTED CURL_ARGS...
  local host="$1" expected="$2" got
  shift 2
  got="$(hc "$host" -o /dev/null -w '%{http_code}' "$@")"
  [ "$got" = "$expected" ] || { echo "expected HTTP ${expected}, got ${got} for: $*"; return 1; }
}
expect_status() { # EXPECTED CMD...: CMD prints a status
  local want="$1" got
  shift
  got="$("$@")"
  [ "$got" = "$want" ] || { echo "expected ${want}, got ${got} from: $*"; return 1; }
}
sha_of() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'; }
# classic_get SLUG PATH [CURL_ARGS...] -> prints the body; classic_status prints the status.
classic_get() { local p="$1/$2"; shift 2; curl -sk -u "x:${MX_TOKEN}" "$@" "${CH}/${p}"; }
classic_status() { local p="$1/$2"; shift 2; curl -sk -o /dev/null -w '%{http_code}' -u "x:${MX_TOKEN}" "$@" "${CH}/${p}"; }
# chartmuseum_post TOKEN SLUG FILE [PROV] -> status (files are relative to the work directory).
chartmuseum_post() {
  local args=(-F "chart=@${WORK}/$3")
  [ -n "${4:-}" ] && args+=(-F "prov=@${WORK}/$4")
  curl -sk -o /dev/null -w '%{http_code}' -u "x:$1" "${args[@]}" "${CH}/$2/api/charts"
}

# ---------------------------------------------------------------- fixtures
# mkchart NAME VERSION [SALT]: a chart directory under /work/charts.
mkchart() {
  local dir="${WORK}/charts/$1"
  mkdir -p "${dir}/templates"
  printf 'apiVersion: v2\nname: %s\nversion: %s\ndescription: matrix chart\nkeywords:\n  - matrix\n' "$1" "$2" >"${dir}/Chart.yaml"
  printf 'salt: "%s"\n' "${3:-none}" >"${dir}/values.yaml"
  printf 'apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-%s\ndata:\n  salt: {{ .Values.salt | quote }}\n' "$1" >"${dir}/templates/cm.yaml"
}
# package V NAME [OUTDIR]: helm package the chart into /work/<OUTDIR> (pkg by default).
package() { helm "$1" pkg package "/work/charts/$2" -d "/work/${3:-pkg}"; }
mkdir -p "${WORK}/pkg" "${WORK}/pull"

mkchart "$APPC" 1.0.0 a
mkchart "$RES" 1.0.0 a
mkchart "${STRICT}web" 1.0.0 s
mkchart "$BIG" 1.0.0 a
dd if=/dev/urandom of="${WORK}/charts/${BIG}/templates/blob.bin" bs=1024 count=2048 2>/dev/null

# ------------------------------------------------------------------- login
login_ok() { helm 4 a registry login "$PA" -u matrix -p "$MX_TOKEN" && helm 3 a registry login "$PA" -u matrix -p "$MX_TOKEN"; }
mx_check "helm registry login stores the token for the registry's own host (Helm 4 and 3)" login_ok
mx_check_fails "a wrong password is rejected" '401|unauthorized|denied' helm 4 bad registry login "$PA" -u matrix -p "wrong-password"
helm 4 a registry login "$PB" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 || fail_setup "login to ${PB}"
mx_check "unauthenticated /v2/ answers 401" hstatus "$HA" 401 "https://${PA}/v2/"
challenge_is_own() {
  local h
  h="$(hc "$HA" -D - -o /dev/null "https://${PA}/v2/" | tr -d '\r' | awk -F': ' 'tolower($1) == "www-authenticate" {print $2}')"
  printf '%s' "$h" | grep -q "realm=\"https://${PA}/v2/token\"" || { echo "challenge: ${h}"; return 1; }
}
mx_check "the 401 challenge realm is the registry's own host" challenge_is_own

# --------------------------------------------------------- push and pull OCI
for V in 4 3; do
  NAME="${WEB}h${V}"
  mkchart "$NAME" 1.0.0 "v${V}"
  mx_check "Helm ${V}: helm package makes the chart archive" package "$V" "$NAME"
  mx_check "Helm ${V}: helm push to oci://${PA}/charts publishes the chart" helm "$V" a push "/work/pkg/${NAME}-1.0.0.tgz" "oci://${PA}/charts"
  pull_oci() {
    rm -rf "${WORK}/pull/oci${V}" && mkdir -p "${WORK}/pull/oci${V}"
    helm "$V" a pull "oci://${PA}/charts/${NAME}" --version 1.0.0 -d "/work/pull/oci${V}" || return 1
    [ "$(sha_of "${WORK}/pull/oci${V}/${NAME}-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${NAME}-1.0.0.tgz")" ] \
      || { echo "the pulled chart differs from the pushed one"; return 1; }
  }
  mx_check "Helm ${V}: helm pull oci:// returns the pushed chart byte for byte" pull_oci
  show_oci() { helm "$V" a show chart "oci://${PA}/charts/${NAME}" --version 1.0.0 | grep -q "^name: ${NAME}$"; }
  mx_check "Helm ${V}: helm show chart oci:// reads the chart's metadata" show_oci
done

repush_same() {
  # A repackage of unchanged files is a new manifest: Helm records a creation
  # time taken from the file's modification time.
  touch "${WORK}/pkg/${WEB}h4-1.0.0.tgz"
  helm 4 a push "/work/pkg/${WEB}h4-1.0.0.tgz" "oci://${PA}/charts"
}
mx_check "pushing the same chart again (a new manifest of the same content) is accepted" repush_same

changed_content() {
  mkchart "${WEB}h4" 1.0.0 changed
  package 4 "${WEB}h4" pkg2 >/dev/null || return 1
  mkchart "${WEB}h4" 1.0.0 v4
  helm 4 a push "/work/pkg2/${WEB}h4-1.0.0.tgz" "oci://${PA}/charts"
}
mx_check_fails "other content for a published version is refused (409 DENIED)" 'DENIED|409|other content|cannot change' changed_content
unchanged_after_refusal() {
  rm -rf "${WORK}/pull/after" && mkdir -p "${WORK}/pull/after"
  helm 4 a pull "oci://${PA}/charts/${WEB}h4" --version 1.0.0 -d /work/pull/after || return 1
  [ "$(sha_of "${WORK}/pull/after/${WEB}h4-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${WEB}h4-1.0.0.tgz")" ]
}
mx_check "the published chart is unchanged after the refused push" unchanged_after_refusal

plus_version() {
  mkchart "$APPC" 1.2.0+build.7 plus
  package 4 "$APPC" >/dev/null || return 1
  helm 4 a push "/work/pkg/${APPC}-1.2.0+build.7.tgz" "oci://${PA}/charts" || return 1
  [ "$(hc "$HA" -o /dev/null -w '%{http_code}' -u "matrix:${MX_TOKEN}" -H 'Accept: application/vnd.oci.image.manifest.v1+json' "https://${PA}/v2/charts/${APPC}/manifests/1.2.0_build.7")" = 200 ] \
    || { echo "no tag 1.2.0_build.7"; return 1; }
  rm -rf "${WORK}/pull/plus" && mkdir -p "${WORK}/pull/plus"
  helm 4 a pull "oci://${PA}/charts/${APPC}" --version 1.2.0+build.7 -d /work/pull/plus || return 1
  [ "$(sha_of "${WORK}/pull/plus/${APPC}-1.2.0+build.7.tgz")" = "$(sha_of "${WORK}/pkg/${APPC}-1.2.0+build.7.tgz")" ]
}
mx_check "a version with build metadata is pushed under an underscore tag and pulls back with its plus" plus_version

# ---------------------------------------------------------- classic repository
repo_add() {
  helm 4 a repo add "mx${RUNID}" "${CLASSIC}/${SA}" --username x --password "$MX_TOKEN" &&
    helm 3 a repo add "mx${RUNID}" "${CLASSIC}/${SA}" --username x --password "$MX_TOKEN"
}
mx_check "helm repo add takes the registry's classic repository URL and credentials (Helm 4 and 3)" repo_add
mx_check "helm repo update reads index.yaml (Helm 4)" helm 4 a repo update
mx_check "helm repo update reads index.yaml (Helm 3)" helm 3 a repo update
for V in 4 3; do
  NAME="${WEB}h${V}"
  in_index() { helm "$V" a search repo "mx${RUNID}/${NAME}" --versions | grep -q "${NAME}.*1.0.0"; }
  mx_check "Helm ${V}: a chart pushed with helm push is in the classic index at once" in_index
  pull_repo() {
    rm -rf "${WORK}/pull/repo${V}" && mkdir -p "${WORK}/pull/repo${V}"
    helm "$V" a pull "mx${RUNID}/${NAME}" --version 1.0.0 -d "/work/pull/repo${V}" || return 1
    [ "$(sha_of "${WORK}/pull/repo${V}/${NAME}-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${NAME}-1.0.0.tgz")" ]
  }
  mx_check "Helm ${V}: helm pull from the repository returns the same bytes as helm pull oci://" pull_repo
  template_repo() { helm "$V" a template rel "mx${RUNID}/${NAME}" --version 1.0.0 | grep -q "name: rel-${NAME}"; }
  mx_check "Helm ${V}: helm template renders a chart installed from the repository" template_repo
done

index_digest() {
  local want got
  want="$(sha_of "${WORK}/pkg/${WEB}h4-1.0.0.tgz")"
  got="$(classic_get "$SA" index.yaml | awk -v n="${WEB}h4" '$0 ~ "^  " n ":" {f=1} f && /digest:/ {print $2; exit}')"
  [ "$want" = "$got" ] || { echo "index digest ${got}, archive sha256 ${want}"; return 1; }
}
mx_check "the index digest is the sha256 of the chart archive" index_digest
index_relative() { classic_get "$SA" index.yaml | grep -q "charts/${WEB}h4/${WEB}h4-1.0.0.tgz"; }
mx_check "the index entries carry URLs relative to the repository" index_relative
mx_check "the classic repository needs a token (401)" expect_status 401 mx_curl -o /dev/null -w '%{http_code}' "${CLASSIC}/${SA}/index.yaml"

# ---------------------------------------------------- conditional index, install
index_conditional() {
  local etag again
  etag="$(curl -sk -D - -o /dev/null -u "x:${MX_TOKEN}" "${CH}/${SA}/index.yaml" | tr -d '\r' | awk -F': ' 'tolower($1) == "etag" {print $2}')"
  [ -n "$etag" ] || { echo "the index has no ETag"; return 1; }
  again="$(curl -sk -D - -o /dev/null -u "x:${MX_TOKEN}" "${CH}/${SA}/index.yaml" | tr -d '\r' | awk -F': ' 'tolower($1) == "etag" {print $2}')"
  [ "$etag" = "$again" ] || { echo "the ETag changed without a change: ${etag} then ${again}"; return 1; }
  [ "$(classic_status "$SA" index.yaml -H "If-None-Match: ${etag}")" = 304 ]
}
mx_check "the index has a stable ETag and answers a matching If-None-Match with 304" index_conditional
for V in 4 3; do
  NAME="${WEB}h${V}"
  install_dry() { helm "$V" a install "rel${V}" "mx${RUNID}/${NAME}" --version 1.0.0 --dry-run=client | grep -q "name: rel${V}-${NAME}"; }
  if [ "$V" = 3 ]; then
    mx_skip "Helm 3: helm install --dry-run resolves a chart of the repository" "Helm 3 needs a reachable cluster even for a client dry run; helm template covers the lookup"
  else
    mx_check "Helm ${V}: helm install --dry-run resolves and renders a chart of the repository" install_dry
  fi
  # A chart that depends on charts of the repository, by URL and by the
  # repository's alias, as Chart.yaml dependencies are written.
  DEP="mxdep${RUNID}h${V}"
  mkdir -p "${WORK}/charts/${DEP}/templates"
  printf 'apiVersion: v2\nname: %s\nversion: 0.1.0\ndependencies:\n  - name: %s\n    version: 1.0.0\n    repository: "%s/%s"\n  - name: %s\n    version: 1.0.0\n    repository: "@mx%s"\n' \
    "$DEP" "${WEB}h4" "$CLASSIC" "$SA" "${WEB}h3" "$RUNID" >"${WORK}/charts/${DEP}/Chart.yaml"
  dep_update() {
    helm "$V" a dependency update "/work/charts/${DEP}" || return 1
    [ "$(sha_of "${WORK}/charts/${DEP}/charts/${WEB}h4-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${WEB}h4-1.0.0.tgz")" ] || { echo "dependency by URL differs"; return 1; }
    [ "$(sha_of "${WORK}/charts/${DEP}/charts/${WEB}h3-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${WEB}h3-1.0.0.tgz")" ] || { echo "dependency by alias differs"; return 1; }
    [ -f "${WORK}/charts/${DEP}/Chart.lock" ]
  }
  mx_check "Helm ${V}: helm dependency update fetches dependencies by repository URL and by alias" dep_update
done

# ------------------------------------------------- ChartMuseum upload, OCI view
mkchart "$APPC" 2.0.0 cm
package 4 "$APPC" >/dev/null || fail_setup "packaging ${APPC}"
printf -- '-----BEGIN PGP SIGNED MESSAGE-----\nmatrix %s\n' "$RUNID" >"${WORK}/pkg/${APPC}-2.0.0.tgz.prov"
mx_check "a ChartMuseum upload (chart and provenance) answers 201" expect_status 201 chartmuseum_post "$MX_TOKEN" "$SA" "pkg/${APPC}-2.0.0.tgz" "pkg/${APPC}-2.0.0.tgz.prov"
cm_via_oci() {
  rm -rf "${WORK}/pull/cm" && mkdir -p "${WORK}/pull/cm"
  helm 4 a pull "oci://${PA}/charts/${APPC}" --version 2.0.0 -d /work/pull/cm || return 1
  [ "$(sha_of "${WORK}/pull/cm/${APPC}-2.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${APPC}-2.0.0.tgz")" ]
}
mx_check "a chart uploaded to the classic repository is pulled with helm pull oci://" cm_via_oci
cm_via_repo_prov() {
  helm 4 a repo update >/dev/null || return 1
  rm -rf "${WORK}/pull/prov" && mkdir -p "${WORK}/pull/prov"
  helm 4 a pull "mx${RUNID}/${APPC}" --version 2.0.0 --prov -d /work/pull/prov || return 1
  [ "$(sha_of "${WORK}/pull/prov/${APPC}-2.0.0.tgz.prov")" = "$(sha_of "${WORK}/pkg/${APPC}-2.0.0.tgz.prov")" ]
}
mx_check "helm pull --prov fetches the provenance file stored next to the chart" cm_via_repo_prov
mx_check "uploading the same chart and provenance again is accepted" expect_status 201 chartmuseum_post "$MX_TOKEN" "$SA" "pkg/${APPC}-2.0.0.tgz" "pkg/${APPC}-2.0.0.tgz.prov"
mx_check "an upload that would drop the provenance is refused (409)" expect_status 409 chartmuseum_post "$MX_TOKEN" "$SA" "pkg/${APPC}-2.0.0.tgz"
cm_changed() {
  mkchart "$APPC" 2.0.0 changed
  package 4 "$APPC" pkg3 >/dev/null || return 1
  mkchart "$APPC" 2.0.0 cm
  chartmuseum_post "$MX_TOKEN" "$SA" "pkg3/${APPC}-2.0.0.tgz"
}
mx_check "an upload with other content for a published version is refused (409)" expect_status 409 cm_changed

provenance_gain_and_drop() {
  package 4 "$RES" >/dev/null || return 1
  helm 4 a push "/work/pkg/${RES}-1.0.0.tgz" "oci://${PA}/charts" || return 1
  printf 'signature %s\n' "$RUNID" >"${WORK}/pkg/${RES}-1.0.0.tgz.prov"
  helm 4 a push "/work/pkg/${RES}-1.0.0.tgz" "oci://${PA}/charts" || { echo "a push that adds provenance was refused"; return 1; }
  rm -f "${WORK}/pkg/${RES}-1.0.0.tgz.prov"
  if helm 4 a push "/work/pkg/${RES}-1.0.0.tgz" "oci://${PA}/charts" 2>"${WORK}/drop.err"; then
    echo "a push that drops provenance was accepted"
    return 1
  fi
  grep -qi 'provenance exists' "${WORK}/drop.err" || { cat "${WORK}/drop.err"; return 1; }
}
mx_check "provenance can be added by a push but not dropped by one" provenance_gain_and_drop

# -------------------------------------------------------------------- rules
one_repository() {
  if helm 4 a push "/work/pkg/${WEB}h4-1.0.0.tgz" "oci://${PA}/team-a" 2>"${WORK}/repo.err"; then
    echo "a second repository was accepted for the chart name"
    return 1
  fi
  grep -qi 'repository' "${WORK}/repo.err" || { cat "${WORK}/repo.err"; return 1; }
}
mx_check "a chart name that lives in charts/ cannot also be pushed to team-a/ (refused, naming the repository)" one_repository
bad_name_upload() {
  mkdir -p "${WORK}/charts/MyChart/templates"
  printf 'apiVersion: v2\nname: MyChart\nversion: 1.0.0\n' >"${WORK}/charts/MyChart/Chart.yaml"
  package 4 MyChart pkg4 >/dev/null || return 1
  chartmuseum_post "$MX_TOKEN" "$SA" "pkg4/MyChart-1.0.0.tgz"
}
mx_check "the classic upload refuses a chart name that is not a valid OCI repository name (422)" expect_status 422 bad_name_upload
helm_push_bad_name() { helm 4 a push /work/pkg4/MyChart-1.0.0.tgz "oci://${PA}/charts"; }
mx_check_fails "helm push itself refuses an upper-case chart name" 'invalid|repository|name' helm_push_bad_name

# ----------------------------------------------------------------- strict mode
package 4 "${STRICT}web" >/dev/null || fail_setup "packaging ${STRICT}web"
strict_push() { helm 4 a push "/work/pkg/${STRICT}web-1.0.0.tgz" "oci://${PB}/charts"; }
mx_check_fails "strict mode refuses a chart no reservation covers (DENIED)" 'DENIED|strict mode' strict_push
strict_message() {
  local out
  out="$(strict_push 2>&1 || true)"
  printf '%s' "$out" | grep -Eqi "no reservation of this registry covers the chart \"${STRICT}web\"" || { echo "$out"; return 1; }
}
mx_check "the refusal names the chart and strict mode" strict_message
strict_stored_nothing() { hstatus "$HB" 404 -u "matrix:${MX_TOKEN}" "https://${PB}/v2/charts/${STRICT}web/manifests/1.0.0"; }
mx_check "the refused push stored nothing" strict_stored_nothing
mx_check "reserving a prefix of the chart name answers 201" expect_status 201 reserve "$REG_B" "$STRICT"
mx_check "after the reservation the same push succeeds" strict_push
# A reservation is a literal prefix of the chart name, whatever the repository
# path; a chart it does not cover is still refused, by either client and over
# the classic upload.
mkchart "${STRICT}db" 1.0.0 s
package 4 "${STRICT}db" >/dev/null || fail_setup "packaging ${STRICT}db"
prefix_other_path() { helm 4 a push "/work/pkg/${STRICT}db-1.0.0.tgz" "oci://${PB}/team/nested"; }
mx_check "the prefix covers another chart whose name starts with it, under any repository path" prefix_other_path
NOPE="mxnop${RUNID}"
mkchart "$NOPE" 1.0.0 n
package 4 "$NOPE" >/dev/null || fail_setup "packaging ${NOPE}"
unreserved_push() { helm 4 a push "/work/pkg/${NOPE}-1.0.0.tgz" "oci://${PB}/charts"; }
mx_check_fails "a chart the reservation does not cover is refused by Helm 4 (DENIED)" 'DENIED|strict mode' unreserved_push
# Helm 3 does not print the registry's message, only the status.
unreserved_push3() { helm 3 a registry login "$PB" -u matrix -p "$MX_TOKEN" >/dev/null && helm 3 a push "/work/pkg/${NOPE}-1.0.0.tgz" "oci://${PB}/charts"; }
mx_check_fails "and by Helm 3, which prints the status only (403 Forbidden)" '403 Forbidden' unreserved_push3
mx_check "the classic upload refuses it too (403)" expect_status 403 chartmuseum_post "$MX_TOKEN" "$SB" "pkg/${NOPE}-1.0.0.tgz"
mx_check "another registry of the organization cannot reserve the same prefix (409)" expect_status 409 reserve "$REG_A" "$STRICT"
ever_hosted_listed() { mx_api "${T}/ever-hosted?ecosystem=helm" | jq -e --arg n "${STRICT}web" 'tostring | contains($n)' >/dev/null; }
mx_check "the published chart name is in the ever-hosted record, and the refused one is not" ever_hosted_listed
ever_hosted_refused_absent() { ! mx_api "${T}/ever-hosted?ecosystem=helm" | jq -e --arg n "$NOPE" 'tostring | contains($n)' >/dev/null; }
mx_check "a refused chart name was not recorded" ever_hosted_refused_absent
mx_check "releasing a chart name that still has versions needs confirmation (409)" expect_status 409 admin DELETE "${T}/ever-hosted?ecosystem=helm&name=${STRICT}web"
independent_registries() {
  # Registry A holds the chart with one content; registry B takes its own.
  mkchart "${WEB}h4" 1.0.0 other
  package 4 "${WEB}h4" pkg5 >/dev/null || return 1
  mkchart "${WEB}h4" 1.0.0 v4
  [ "$(admin PATCH "${T}/registries/${REG_B}" '{"strict_mode":false}')" = 200 ] || return 1
  helm 4 a push "/work/pkg5/${WEB}h4-1.0.0.tgz" "oci://${PB}/charts"
}
mx_check "the same chart name and version in another registry takes its own content" independent_registries
classic_only() {
  [ "$(chartmuseum_post "$MX_TOKEN" "$SC" "pkg/${APPC}-2.0.0.tgz")" = 201 ] || return 1
  classic_get "$SC" index.yaml | grep -q "charts/${APPC}/${APPC}-2.0.0.tgz" || return 1
  helm 4 a repo add "mx${RUNID}c" "${CLASSIC}/${SC}" --username x --password "$MX_TOKEN" >/dev/null || return 1
  rm -rf "${WORK}/pull/classic" && mkdir -p "${WORK}/pull/classic"
  helm 4 a pull "mx${RUNID}c/${APPC}" --version 2.0.0 -d /work/pull/classic || return 1
  [ "$(sha_of "${WORK}/pull/classic/${APPC}-2.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${APPC}-2.0.0.tgz")" ]
}
mx_check "a path-addressed registry (no OCI view) takes uploads and serves the classic repository" classic_only

# ----------------------------------------------------------------- permissions
ro_read() {
  helm 4 ro repo add "mx${RUNID}ro" "${CLASSIC}/${SA}" --username x --password "$RO_TOKEN" >/dev/null || return 1
  helm 4 ro repo update >/dev/null || return 1
  helm 4 ro registry login "$PA" -u matrix -p "$RO_TOKEN" >/dev/null || return 1
  helm 4 ro show chart "oci://${PA}/charts/${WEB}h4" --version 1.0.0 >/dev/null
}
mx_check "a reader token reads over both views" ro_read
ro_push() { helm 4 ro push "/work/pkg/${RES}-1.0.0.tgz" "oci://${PA}/ro"; }
mx_check_fails "a reader token cannot push (DENIED)" 'DENIED|403|insufficient permission|helm:publish' ro_push
mx_check "a reader token cannot upload to the classic repository (403)" expect_status 403 chartmuseum_post "$RO_TOKEN" "$SA" "pkg/${APPC}-2.0.0.tgz"
ro_push3() { helm 3 ro registry login "$PA" -u matrix -p "$RO_TOKEN" >/dev/null && helm 3 ro push "/work/pkg/${RES}-1.0.0.tgz" "oci://${PA}/ro"; }
mx_check_fails "Helm 3: a reader token cannot push either, and the client prints the reason" 'DENIED|403|insufficient permission|helm:publish' ro_push3
# A token with no Helm permission at all (it holds only npm:pull): what each
# client prints for a 403 on the repository and on the registry.
NP="$(mx_mint_token "kurra-matrix-nohelm-${MX_RUN}" pull '["npm:pull"]')"
NP_TOKEN="$(printf '%s' "$NP" | jq -r '.plaintext // empty')"
NP_ID="$(printf '%s' "$NP" | jq -r '.sp // empty')"
[ -n "$NP_TOKEN" ] || fail_setup "could not mint a token without Helm permissions"
mx_on_exit "mx_drop_principal ${NP_ID}"
mx_check "a token without helm:pull is refused (403) on the index and on a chart" expect_status 403 sh -c "curl -sk -o /dev/null -w '%{http_code}' -u 'x:${NP_TOKEN}' '${CH}/${SA}/index.yaml'"
for V in 4 3; do
  np_repo() { helm "$V" np repo add "mx${RUNID}np" "${CLASSIC}/${SA}" --username x --password "$NP_TOKEN"; }
  mx_check_fails "Helm ${V}: helm repo add without helm:pull fails with the 403 the server sent" '403|Forbidden|helm:pull|permission' np_repo
  np_pull() { helm "$V" np registry login "$PA" -u matrix -p "$NP_TOKEN" >/dev/null && helm "$V" np pull "oci://${PA}/charts/${WEB}h4" --version 1.0.0 -d /work/pull; }
  mx_check_fails "Helm ${V}: helm pull oci:// without helm:pull fails with the 403 the server sent" '403|Forbidden|DENIED|helm:pull' np_pull
done
ro_admin_remove() {
  curl -sk -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer ${RO_TOKEN}" -H 'Content-Type: application/json' \
    -d "{\"name\":\"${WEB}h4\",\"version\":\"1.0.0\"}" "${MX_HOST_BASE}${T}/registries/${REG_A}/helm-charts/remove"
}
mx_check "a reader token cannot remove a chart through the admin API (403)" expect_status 403 ro_admin_remove

# -------------------------------------------------------------------- removal
mkchart "$RES" 2.0.0 r
package 4 "$RES" >/dev/null || fail_setup "packaging ${RES} 2.0.0"
helm 4 a push "/work/pkg/${RES}-2.0.0.tgz" "oci://${PA}/charts" >/dev/null 2>&1 || fail_setup "pushing ${RES} 2.0.0"
helm 4 b registry login "$PA" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 || fail_setup "login to ${PA} as client b"
tag_delete() { hstatus "$HA" 202 -X DELETE -u "matrix:${MX_TOKEN}" "https://${PA}/v2/charts/${RES}/manifests/2.0.0"; }
mx_check "deleting the version's tag over OCI answers 202" tag_delete
removed_everywhere() {
  helm 4 b repo add "mx${RUNID}b" "${CLASSIC}/${SA}" --username x --password "$MX_TOKEN" >/dev/null || return 1
  helm 4 b repo update >/dev/null || return 1
  if helm 4 b search repo "mx${RUNID}b/${RES}" --versions | grep -q "${RES}.*2.0.0"; then
    echo "the removed version is still in the index"
    return 1
  fi
  [ "$(classic_status "$SA" "charts/${RES}/${RES}-2.0.0.tgz")" = 404 ] || { echo "the download is not a 404"; return 1; }
  rm -rf "${WORK}/pull/gone" && mkdir -p "${WORK}/pull/gone"
  if helm 4 b pull "oci://${PA}/charts/${RES}" --version 2.0.0 -d /work/pull/gone 2>"${WORK}/gone.err"; then
    echo "the removed version still pulls over OCI"
    return 1
  fi
  grep -Eqi 'not found|404|MANIFEST_UNKNOWN' "${WORK}/gone.err" || { echo "the pull failed, but not as a missing version:"; cat "${WORK}/gone.err"; return 1; }
  helm 4 b search repo "mx${RUNID}b/${RES}" --versions | grep -q "${RES}.*1.0.0"
}
mx_check "the removed version is gone from the index, the download and helm pull oci:// at once; its other version stays" removed_everywhere
repush_removed() {
  touch "${WORK}/pkg/${RES}-2.0.0.tgz"
  if helm 4 a push "/work/pkg/${RES}-2.0.0.tgz" "oci://${PA}/charts" 2>"${WORK}/removed.err"; then
    echo "a removed version was pushed again"
    return 1
  fi
  grep -qi 'removed' "${WORK}/removed.err" || { cat "${WORK}/removed.err"; return 1; }
  [ "$(chartmuseum_post "$MX_TOKEN" "$SA" "pkg/${RES}-2.0.0.tgz")" = 409 ]
}
mx_check "a removed version cannot be pushed again, over OCI or the classic upload" repush_removed
mx_check "the administrator's restore answers 200" expect_status 200 admin POST "${T}/registries/${REG_A}/helm-charts/restore" "{\"name\":\"${RES}\",\"version\":\"2.0.0\"}"
restored_everywhere() {
  helm 4 b repo update >/dev/null || return 1
  helm 4 b search repo "mx${RUNID}b/${RES}" --versions | grep -q "${RES}.*2.0.0" || { echo "not back in the index"; return 1; }
  rm -rf "${WORK}/pull/back" && mkdir -p "${WORK}/pull/back"
  helm 4 b pull "oci://${PA}/charts/${RES}" --version 2.0.0 -d /work/pull/back || return 1
  [ "$(sha_of "${WORK}/pull/back/${RES}-2.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${RES}-2.0.0.tgz")" ]
}
mx_check "the restored version is back in the index and pulls over OCI" restored_everywhere
repush_restored() { helm 4 a push "/work/pkg/${RES}-2.0.0.tgz" "oci://${PA}/charts"; }
mx_check "the restored version can be pushed again" repush_restored

cm_delete() { curl -sk -o /dev/null -w '%{http_code}' -X DELETE -u "x:${MX_TOKEN}" "${CH}/${SA}/api/charts/${RES}/2.0.0"; }
mx_check "the ChartMuseum DELETE removes the version (200)" expect_status 200 cm_delete
mx_check "the version answers 404 after the ChartMuseum DELETE" expect_status 404 classic_status "$SA" "charts/${RES}/${RES}-2.0.0.tgz"
mx_check "removing what is removed already is a 404" expect_status 404 admin POST "${T}/registries/${REG_A}/helm-charts/remove" "{\"name\":\"${RES}\",\"version\":\"2.0.0\"}"
mx_check "the admin route removes a version too (200)" expect_status 200 admin POST "${T}/registries/${REG_A}/helm-charts/remove" "{\"name\":\"${WEB}h3\",\"version\":\"1.0.0\",\"reason\":\"matrix\"}"
mx_check "the version removed through the admin API answers 404" expect_status 404 classic_status "$SA" "charts/${WEB}h3/${WEB}h3-1.0.0.tgz"
admin_listing() {
  mx_api "${T}/registries/${REG_A}/helm-charts" | jq -e --arg n "${WEB}h4" 'any(.data[]; .name == $n and .version == "1.0.0")' >/dev/null
}
mx_check "the admin listing shows the live versions" admin_listing
published_audited() {
  mx_api "${T}/audit-events?limit=300" | jq -e --arg r "helm/${SA}/charts/${WEB}h4@1.0.0" 'any(.data[]; .action == "hosted.publish" and (.artifact | startswith($r)))' >/dev/null
}
mx_check "the push is recorded in the audit log" published_audited

# -------------------------------------------------------------------- limits
big_chart() { package 4 "$BIG" >/dev/null && helm 4 a push "/work/pkg/${BIG}-1.0.0.tgz" "oci://${PA}/charts"; }
mx_check_fails "an oversize chart (~2 MiB, the stack sets 1 MiB) is refused over helm push" 'SIZE_INVALID|413|exceeds|too large' big_chart
mx_check "an oversize chart is refused by the classic upload (413)" expect_status 413 chartmuseum_post "$MX_TOKEN" "$SA" "pkg/${BIG}-1.0.0.tgz"

# ============================================================ blocked versions
# A manual block on one chart version leaves it out of the classic index and
# the OCI tag list, so a version range resolves around it, and refuses its
# download with 451. A chart is judged by its name and chart version.
mx_on_exit "mx_unblock helm true '${BLK}' 2.0.0"
expect_value() { # WANT CMD...: CMD prints WANT
  local want="$1" got
  shift
  got="$("$@")"
  [ "$got" = "$want" ] || { echo "got '${got}', expected '${want}'"; return 1; }
}
blk_tags() { # the tags the OCI repository lists
  hc "$HA" -u "matrix:${MX_TOKEN}" "https://${PA}/v2/charts/${BLK}/tags/list" | jq -r '[.tags[]?] | sort | join(" ")'
}
blk_index_versions() { classic_get "$SA" index.yaml | awk -v n="$BLK" '/^  [^ -]/ {c = ($1 == n ":")} c && /^ +(- )?version:/ {print $NF}' | sort | tr '\n' ' '; }
# blk_pull V SOURCE CONSTRAINT: pull with a version range and print the archive's name
blk_pull() {
  local v="$1" dir="pull/blk$1$RANDOM"
  mkdir -p "${WORK}/${dir}"
  helm "$v" a repo update >/dev/null || return 1
  helm "$v" a pull "$2" --version "$3" -d "/work/${dir}" >/dev/null || return 1
  ls "${WORK}/${dir}"
}
mkchart "$BLK" 1.0.0 b1
package 4 "$BLK" >/dev/null || fail_setup "packaging ${BLK} 1.0.0"
mkchart "$BLK" 2.0.0 b2
package 4 "$BLK" >/dev/null || fail_setup "packaging ${BLK} 2.0.0"
mx_check "push the first version of the chart to be blocked (1.0.0)" helm 4 a push "/work/pkg/${BLK}-1.0.0.tgz" "oci://${PA}/charts"
mx_check "push the second version (2.0.0)" helm 4 a push "/work/pkg/${BLK}-2.0.0.tgz" "oci://${PA}/charts"
mx_check "before the block the OCI tag list carries both versions" expect_value "1.0.0 2.0.0" blk_tags
mx_check "before the block the classic index carries both versions" expect_value "1.0.0 2.0.0 " blk_index_versions
mx_check "blocking 2.0.0 answers 201" expect_value 201 mx_block helm true "$BLK" 2.0.0
mx_check "the OCI tag list leaves the blocked version out" expect_value "1.0.0" blk_tags
mx_check "the classic index leaves the blocked version out" expect_value "1.0.0 " blk_index_versions
blocked_download() {
  local body
  local got
  got="$(classic_status "$SA" "charts/${BLK}/${BLK}-2.0.0.tgz")"
  [ "$got" = 451 ] || { echo "the download answered ${got}, not 451"; return 1; }
  body="$(classic_get "$SA" "charts/${BLK}/${BLK}-2.0.0.tgz")"
  [[ "$body" == *"$MX_BLOCK_REASON"* ]] || { echo "451 body without the reason: ${body}"; return 1; }
}
mx_check "the blocked version's classic download is refused (451) with the reason" blocked_download
blocked_manifest() { # the manifest of the blocked tag: GET and HEAD
  hstatus "$HA" 451 -u "matrix:${MX_TOKEN}" -H 'Accept: application/vnd.oci.image.manifest.v1+json' "https://${PA}/v2/charts/${BLK}/manifests/2.0.0" &&
    hstatus "$HA" 451 -I -u "matrix:${MX_TOKEN}" -H 'Accept: application/vnd.oci.image.manifest.v1+json' "https://${PA}/v2/charts/${BLK}/manifests/2.0.0"
}
mx_check "the blocked tag's OCI manifest is refused (451)" blocked_manifest
mx_check "the other version's classic download is served" expect_status 200 classic_status "$SA" "charts/${BLK}/${BLK}-1.0.0.tgz"
for V in 4 3; do
  mx_check "Helm ${V}: a range from the classic repository resolves around the blocked version" \
    expect_value "${BLK}-1.0.0.tgz" blk_pull "$V" "mx${RUNID}/${BLK}" '>=1.0.0'
  exact_blocked() { helm "$V" a pull "mx${RUNID}/${BLK}" --version 2.0.0 -d "/work/pull/blkx${V}"; }
  mx_check_fails "Helm ${V}: asking the classic repository for the blocked version fails" 'not found|no chart version' exact_blocked
  mx_check "Helm ${V}: a range from the OCI repository resolves around the blocked version" \
    expect_value "${BLK}-1.0.0.tgz" blk_pull "$V" "oci://${PA}/charts/${BLK}" '>=1.0.0'
  exact_blocked_oci() { mkdir -p "${WORK}/pull/blkxo${V}" && helm "$V" a pull "oci://${PA}/charts/${BLK}" --version 2.0.0 -d "/work/pull/blkxo${V}"; }
  mx_check_fails "Helm ${V}: asking the OCI repository for the blocked version fails" 'not found|404|451|MANIFEST_UNKNOWN|legal' exact_blocked_oci
done
BLKDEP="mxblkdep${RUNID}"
mkdir -p "${WORK}/charts/${BLKDEP}/templates"
printf 'apiVersion: v2\nname: %s\nversion: 0.1.0\ndependencies:\n  - name: %s\n    version: ">=1.0.0"\n    repository: "%s/%s"\n' \
  "$BLKDEP" "$BLK" "$CLASSIC" "$SA" >"${WORK}/charts/${BLKDEP}/Chart.yaml"
blk_dependency() {
  rm -rf "${WORK}/charts/${BLKDEP}/charts" "${WORK}/charts/${BLKDEP}/Chart.lock"
  helm 4 a dependency update "/work/charts/${BLKDEP}" >/dev/null || return 1
  ls "${WORK}/charts/${BLKDEP}/charts"
}
mx_check "helm dependency update resolves a range around the blocked version" expect_value "${BLK}-1.0.0.tgz" blk_dependency
mx_check "unblocking answers 204" expect_value 204 mx_unblock helm true "$BLK" 2.0.0
mx_check "the OCI tag list carries both versions again" expect_value "1.0.0 2.0.0" blk_tags
mx_check "the classic index carries both versions again" expect_value "1.0.0 2.0.0 " blk_index_versions
mx_check "a range from the classic repository gets 2.0.0 again" expect_value "${BLK}-2.0.0.tgz" blk_pull 4 "mx${RUNID}/${BLK}" '>=1.0.0'
mx_check "a range from the OCI repository gets 2.0.0 again" expect_value "${BLK}-2.0.0.tgz" blk_pull 3 "oci://${PA}/charts/${BLK}" '>=1.0.0'

# ================================================================ delivery mode
# Registry A serves the same chart over OCI (which may redirect) and from its
# classic repository (always proxied: Helm sends its credentials again to a
# redirect target and doesn't check a chart's digest). Registry C is
# classic only, so the API refuses redirect on it.
mx_dlv_restore "$REG_A"
mx_dlv_tenant_init
DLV_CHART="${WEB}h4"
DLV_LAYER="sha256:$(sha_of "${WORK}/pkg/${DLV_CHART}-1.0.0.tgz")"
# dlv_pull_oci V: a fresh Helm V (empty home and cache) logs in and pulls the
# chart over OCI; the bytes must be the pushed chart's.
dlv_pull_oci() {
  local v="$1" name="dlv$1$RANDOM" dir="pull/dlv$1$RANDOM"
  mkdir -p "${WORK}/${dir}"
  helm "$v" "$name" registry login "$PA" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 || { echo "login failed"; return 1; }
  helm "$v" "$name" pull "oci://${PA}/charts/${DLV_CHART}" --version 1.0.0 -d "/work/${dir}" || return 1
  [ "$(sha_of "${WORK}/${dir}/${DLV_CHART}-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${DLV_CHART}-1.0.0.tgz")" ] \
    || { echo "the pulled chart differs from the pushed one"; return 1; }
}
# dlv_pull_classic: Helm 4 pulls the chart from registry A's classic repository.
dlv_pull_classic() {
  local dir="pull/dlvc$RANDOM"
  mkdir -p "${WORK}/${dir}"
  helm 4 a repo update >/dev/null || return 1
  helm 4 a pull "mx${RUNID}/${DLV_CHART}" --version 1.0.0 -d "/work/${dir}" || return 1
  [ "$(sha_of "${WORK}/${dir}/${DLV_CHART}-1.0.0.tgz")" = "$(sha_of "${WORK}/pkg/${DLV_CHART}-1.0.0.tgz")" ]
}
dlv_layer_307() {
  local got
  mx_delivery "$REG_A" redirect || return 1
  got="$(hc "$HA" -o /dev/null -w '%{http_code} %{redirect_url}' -u "matrix:${MX_TOKEN}" "https://${PA}/v2/charts/${DLV_CHART}/blobs/${DLV_LAYER}")"
  case "$got" in "307 https://${MX_STORAGE_HOST}/"*) ;; *) echo "expected a 307 to storage, got: ${got%%\?*}"; return 1 ;; esac
}
for V in 4 3; do
  mx_check "delivery proxy: Helm ${V} pulls oci:// without touching storage" mx_dlv_proxy "$REG_A" dlv_pull_oci "$V"
done
mx_check "delivery redirect: the chart layer answers 307 to storage" dlv_layer_307
for V in 4 3; do
  mx_check "delivery redirect: Helm ${V} pulls oci:// from storage (same bytes, no Authorization)" \
    mx_dlv_redirect "$REG_A" dlv_pull_oci "$V"
done
dlv_classic_stays_proxy() {
  mx_delivery "$REG_A" redirect || return 1
  mx_storage_reset
  dlv_pull_classic || return 1
  mx_storage_untouched
}
mx_check "delivery redirect: the same registry's classic repository still streams (Helm 4)" dlv_classic_stays_proxy
mx_check "delivery: redirect is refused (422) on a classic-only registry" mx_dlv_refused "$REG_C"
mx_check "delivery: with the tenant set to redirect, the classic repository still streams" \
  mx_dlv_proxy_only "$REG_C" dlv_pull_classic
mx_dlv_tenant_reset

# ------------------------------------------------------------ registry removal
registry_removed() {
  local s
  s="$(admin DELETE "${T}/registries/${REG_C}")"
  [ "$s" -lt 300 ] || { echo "removing the registry answered ${s}"; return 1; }
  [ "$(classic_status "$SC" index.yaml)" = 404 ]
}
mx_check "a removed registry stops serving (404)" registry_removed

mx_finish
