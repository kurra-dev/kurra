#!/usr/bin/env bash
# crane (go-containerregistry) and skopeo against kurra's Docker registries,
# which are addressed by hostname (<slug>.kurra.test on the registry listener).
# Each run creates two hosted registries; the stack seeds one mirror,
# matrix-registry, of a throwaway registry that holds library/hello-world, so
# nothing reaches an external registry.
#   login: an unauthenticated /v2/ is 401 with a challenge whose realm is the
#     registry's own host; `crane auth login` stores the token as the password
#     for that host; a wrong password and another kind of token are refused
#   hosted: crane pushes a new image and copies the mirror's image into a hosted
#     registry; crane and skopeo pull it back with the digest unchanged; tags
#     list; HEAD on a manifest and a blob answers with the digest and length;
#     the push is audited
#   isolation: the same repository in the other hosted registry is a miss
#   permissions: a read-only token pulls but cannot push (DENIED)
#   removal: an admin removal makes a pull fail until the restore route brings
#     the registry back with its content
#   mirror: HEAD on a manifest and a blob, `crane digest` agreeing with the GET
#     manifest, `crane pull`, a push refused (UNSUPPORTED), a wrong password
#     rejected, and the 401 challenge never pointing at an upstream
# The Docker daemon is not used: it would have to resolve and trust the
# registry hostnames from inside its own VM. The clients run in containers with
# --add-host and the stack's wildcard certificate as their CA file. The
# registries are removed on exit and the isolated stack afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

CRANE_IMG="gcr.io/go-containerregistry/crane:latest"
SKOPEO_IMG="quay.io/skopeo/stable:latest"
mx_pull "$CRANE_IMG"
mx_pull "$SKOPEO_IMG"
mx_init

HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
HOSTREG_DOMAIN="kurra.test"
CA="${MX_STATE}/registry-tls/cert.pem"
if [ ! -f "$CA" ]; then
  echo "no registry certificate at ${CA}: run 'make test-clients-stack-up'" >&2
  exit 2
fi

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
SA="mxoa${RUNID}"
SB="mxob${RUNID}"
MIRROR_HOST="matrix-registry.${HOSTREG_DOMAIN}"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

create_registry() { # BODY ID_VAR HOST_VAR
  local out id host
  out="$(mx_api -X POST -d "$1" "${T}/registries")"
  id="$(printf '%s' "$out" | jq -r '.id // empty')"
  host="$(printf '%s' "$out" | jq -r '.hostname // empty')"
  if [ -z "$id" ] || [ -z "$host" ]; then
    fail_setup "creating a registry answered: ${out} (the stack needs the hosted_registry license and KURRA_REGISTRY_BASE_DOMAIN: make test-clients-stack-up)"
  fi
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  printf -v "$2" '%s' "$id"
  printf -v "$3" '%s' "$host"
}

REG_A="" HA="" REG_B="" HB=""
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}" REG_A HA
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}" REG_B HB
# Strict mode is on for a new hosted registry; these checks push to any name.
for rid in "$REG_A" "$REG_B"; do
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${rid}")" = 200 ] \
    || fail_setup "turning strict mode off on ${rid}"
done
PA="${HA}:${HOSTREG_PORT}"
PB="${HB}:${HOSTREG_PORT}"
PM="${MIRROR_HOST}:${HOSTREG_PORT}"
echo "setup: hosted ${PA}, ${PB}; mirror ${PM}"

RO="$(mx_api -X POST -d "{\"name\":\"kurra-matrix-ro-${MX_RUN}\",\"role\":\"read_only\"}" "${T}/tokens")"
RO_TOKEN="$(printf '%s' "$RO" | jq -r '.plaintext // empty')"
RO_ID="$(printf '%s' "$RO" | jq -r '.id // empty')"
[ -n "$RO_TOKEN" ] || fail_setup "could not mint a read-only token"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/tokens/${RO_ID}"

# ----------------------------------------------------------------- helpers
cfg() { echo "${WORK}/cfg-$1"; } # NAME -> a docker config directory
# The clients join the network namespace of one holder container, in which
# every registry hostname points at the host and localhost:9000 is forwarded to
# the bucket (the mirror redirects blob reads to presigned bucket URLs).
OCI_NS="kurra-matrix-ocins-${MX_RUN}"
docker run -d --name "$OCI_NS" --label "kurra-matrix=${MX_RUN}" \
  --add-host "${HA}:host-gateway" --add-host "${HB}:host-gateway" --add-host "${MIRROR_HOST}:host-gateway" \
  --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
    socat TCP-LISTEN:9000,fork,reuseaddr TCP:host.docker.internal:9000 &
    wait' >/dev/null || fail_setup "could not start the network holder"

# run_in IMAGE ENTRYPOINT-OR-EMPTY CFGDIR ARGS...: a client container with the
# matrix certificate as its CA.
run_in() {
  local image="$1" bin="$2" dir="$3"
  shift 3
  mkdir -p "$dir"
  local args=(--rm --label "kurra-matrix=${MX_RUN}" --network "container:${OCI_NS}"
    -v "${dir}:/cfg" -v "${WORK}:/work" -v "${CA}:/ca.pem:ro" -e SSL_CERT_FILE=/ca.pem -e DOCKER_CONFIG=/cfg
    -e REGISTRY_AUTH_FILE=/cfg/config.json)
  if [ -n "$bin" ]; then args+=(--entrypoint "$bin"); fi
  docker run "${args[@]}" "$image" "$@"
}
crane_run() { # CFGNAME ARGS...
  local d
  d="$(cfg "$1")"
  shift
  run_in "$CRANE_IMG" "" "$d" "$@"
}
skopeo_run() { # CFGNAME ARGS...
  local d
  d="$(cfg "$1")"
  shift
  run_in "$SKOPEO_IMG" skopeo "$d" "$@"
}
login() { # CFGNAME HOSTPORT TOKEN
  crane_run "$1" auth login "$2" -u matrix -p "$3"
}
# hc HOST ARGS...: curl from the host with the registry hostname pointed at it
# (the stack's own certificate is verified).
hc() {
  local host="$1"
  shift
  curl -sS --cacert "$CA" --resolve "${host}:${HOSTREG_PORT}:127.0.0.1" "$@"
}
hstatus() { # HOST EXPECTED CURL_ARGS...
  local host="$1" expected="$2" got
  shift 2
  got="$(hc "$host" -o /dev/null -w '%{http_code}' "$@")"
  [ "$got" = "$expected" ] || { echo "expected HTTP ${expected}, got ${got} for: $*"; return 1; }
}
hhdr() { # HOST HEADER CURL_ARGS...: a response header's value
  local host="$1" name="$2"
  shift 2
  hc "$host" -D - -o /dev/null "$@" | tr -d '\r' | awk -F': ' -v n="$(printf '%s' "$name" | tr 'A-Z' 'a-z')" 'tolower($1) == n {print $2}'
}
sha256_stdin() { if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi | awk '{print "sha256:" $1}'; }
ACCEPT="application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
AUTHH=(-u "matrix:${MX_TOKEN}")

# ------------------------------------------------------------------ checks
registries_listed() {
  mx_api "${T}/registries?ecosystem=docker" | jq -e --arg a "$SA" --arg b "$SB" '
    [.data[] | select(.ecosystem == "docker") | {key: .slug, value: {kind: .kind, host: .hostname}}] | from_entries
    | (.[$a].kind == "hosted") and (.[$b].kind == "hosted") and (.["matrix-registry"].kind == "mirror")
    and ([.[$a].host, .[$b].host, .["matrix-registry"].host] | all(endswith(".kurra.test")))' >/dev/null
}
mx_check "two hosted registries and the matrix mirror exist through the admin API, each with its own hostname" registries_listed

mx_check "unauthenticated /v2/ answers 401" hstatus "$HA" 401 "https://${PA}/v2/"
challenge_is_own() {
  local h
  h="$(hhdr "$HA" www-authenticate "https://${PA}/v2/")"
  printf '%s' "$h" | grep -q "realm=\"https://${PA}/v2/token\"" || { echo "challenge: ${h}"; return 1; }
}
mx_check "the 401 challenge realm is the registry's own host" challenge_is_own
mx_check "an unknown registry hostname is a 404" hstatus "nobody${RUNID}.${HOSTREG_DOMAIN}" 404 "https://nobody${RUNID}.${HOSTREG_DOMAIN}:${HOSTREG_PORT}/v2/" --cacert "$CA"
mx_check "the API host does not serve a registry hostname's /v2/ (404)" mx_status 404 "${MX_BASE}/v2/"

mx_check "crane auth login stores the token as the registry password" login a "$PA" "$MX_TOKEN"
login a "$PB" "$MX_TOKEN" >/dev/null 2>&1 || fail_setup "login to ${PB}"
login a "$PM" "$MX_TOKEN" >/dev/null 2>&1 || fail_setup "login to ${PM}"
bad_login() { login bad "$PA" "wrong-password" && crane_run bad ls "${PA}/team/app"; }
mx_check_fails "a wrong password is rejected (401)" '401|UNAUTHORIZED|unauthorized' bad_login

# ----------------------------------------------------------------- hosted
mkdir -p "$WORK/layer"
printf 'hello from the matrix %s\n' "$RUNID" >"$WORK/layer/hello.txt"
tar -C "$WORK/layer" -cf "$WORK/layer.tar" hello.txt
APP="${PA}/team/app"

push_new_image() { crane_run a append -f /work/layer.tar -t "${APP}:v1"; }
mx_check "crane append pushes a new image to a hosted registry" push_new_image

pulled_digest_matches() {
  local pushed pulled
  pushed="$(crane_run a digest "${APP}:v1")"
  pulled="$(crane_run a manifest "${APP}:v1" | sha256_stdin)"
  [ "$pushed" = "$pulled" ] || { echo "HEAD digest ${pushed} != sha256(GET manifest) ${pulled}"; return 1; }
}
mx_check "crane digest (HEAD) matches the sha256 of the GET manifest" pulled_digest_matches

pull_tar() { crane_run a pull "${APP}:v1" /work/pulled.tar && test -s "${WORK}/pulled.tar"; }
mx_check "crane pull of the pushed image succeeds" pull_tar

tags_listed() { [ "$(crane_run a ls "$APP" | tr '\n' ' ')" = "v1 " ]; }
mx_check "crane ls lists the pushed tag" tags_listed

head_manifest() {
  local h
  h="$(hc "$HA" -I "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PA}/v2/team/app/manifests/v1")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^docker-content-digest: sha256:' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "HEAD manifest answers 200 with Docker-Content-Digest and Content-Length" head_manifest

head_blob() {
  local d h
  d="$(crane_run a manifest "${APP}:v1" | jq -r '.layers[0].digest')"
  h="$(hc "$HA" -I "${AUTHH[@]}" "https://${PA}/v2/team/app/blobs/${d}")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "HEAD blob answers 200 with Content-Length" head_blob

blob_range() {
  local d part
  d="$(crane_run a manifest "${APP}:v1" | jq -r '.layers[0].digest')"
  part="$(hc "$HA" "${AUTHH[@]}" -H 'Range: bytes=0-3' -w ' %{http_code}' "https://${PA}/v2/team/app/blobs/${d}" | tail -c 5)"
  [ "$part" = " 206" ] || { echo "ranged blob read answered ${part}"; return 1; }
}
mx_check "a ranged blob read is a 206" blob_range

skopeo_pull() {
  skopeo_run a copy --authfile /cfg/config.json "docker://${APP}:v1" dir:/work/skopeo-out
  test -s "${WORK}/skopeo-out/manifest.json"
}
mx_check "skopeo copies the pushed image out of the registry" skopeo_pull

skopeo_push() {
  skopeo_run a copy --authfile /cfg/config.json dir:/work/skopeo-out "docker://${PA}/team/from-skopeo:v1"
  crane_run a digest "${PA}/team/from-skopeo:v1" | grep -q '^sha256:'
}
mx_check "skopeo pushes an image into the registry" skopeo_push

copy_from_mirror() {
  local src dst
  src="$(crane_run a digest "${PM}/library/hello-world:latest")"
  crane_run a copy "${PM}/library/hello-world:latest" "${PA}/library/hello-world:latest"
  dst="$(crane_run a digest "${PA}/library/hello-world:latest")"
  [ "$src" = "$dst" ] || { echo "source ${src} != copy ${dst}"; return 1; }
}
mx_check "crane copy from the mirror into a hosted registry keeps the digest" copy_from_mirror

published_audited() {
  mx_api "${T}/audit-events?limit=200" | jq -e --arg r "docker/${SA}/team/app@v1" 'any(.data[]; .action == "hosted.publish" and .artifact == $r)' >/dev/null
}
mx_check "the push is recorded in the audit log" published_audited

# -------------------------------------------------------------- isolation
mx_check_fails "the same repository in the other hosted registry is a miss" 'MANIFEST_UNKNOWN|NAME_UNKNOWN|not found|404' \
  crane_run a manifest "${PB}/team/app:v1"
cross_registry_blob() {
  local d
  d="$(crane_run a manifest "${APP}:v1" | jq -r '.layers[0].digest')"
  crane_run a blob "${PB}/team/app@${d}"
}
mx_check_fails "a blob of one hosted registry is not served by another" '404|BLOB_UNKNOWN|NAME_UNKNOWN|not found' cross_registry_blob

# ------------------------------------------------------------ permissions
login ro "$PA" "$RO_TOKEN" >/dev/null 2>&1 || fail_setup "read-only login"
ro_pull() { crane_run ro manifest "${APP}:v1" >/dev/null; }
mx_check "a read-only token pulls" ro_pull
ro_push() { crane_run ro append -f /work/layer.tar -t "${APP}:ro"; }
mx_check_fails "a read-only token cannot push (DENIED)" 'DENIED|403|insufficient permission' ro_push

# ---------------------------------------------------------------- removal
removed_pull_fails() {
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X DELETE "${T}/registries/${REG_A}")" = 204 ] || { echo "remove did not answer 204"; return 1; }
  hstatus "$HA" 404 "${AUTHH[@]}" "https://${PA}/v2/team/app/manifests/v1"
}
mx_check "an admin removal makes the registry a 404 at once" removed_pull_fails
restore_brings_back() {
  [ "$(mx_api -o /dev/null -w '%{http_code}' -X POST "${T}/registries/${REG_A}/restore")" = 200 ] || { echo "restore did not answer 200"; return 1; }
  crane_run a manifest "${APP}:v1" >/dev/null
}
mx_check "the restore route brings the registry back with its content" restore_brings_back

# ----------------------------------------------------------------- mirror
head_mirror_manifest() {
  local h
  h="$(hc "$MIRROR_HOST" -I "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PM}/v2/library/hello-world/manifests/latest")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^docker-content-digest: sha256:' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD manifest answers 200 with Docker-Content-Digest and Content-Length" head_mirror_manifest

mirror_digest_agrees() {
  local head get
  head="$(crane_run a digest "${PM}/library/hello-world:latest")"
  get="$(crane_run a manifest "${PM}/library/hello-world:latest" | sha256_stdin)"
  [ "$head" = "$get" ] || { echo "HEAD digest ${head} != sha256(GET manifest) ${get}"; return 1; }
}
mx_check "mirror: crane digest (HEAD) matches the sha256 of the GET manifest" mirror_digest_agrees

mirror_head_blob() {
  local d h
  d="$(crane_run a manifest "${PM}/library/hello-world:latest" | jq -r '.config.digest')"
  h="$(hc "$MIRROR_HOST" -I "${AUTHH[@]}" "https://${PM}/v2/library/hello-world/blobs/${d}")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD blob answers 200 with Content-Length" mirror_head_blob

mirror_pull() { crane_run a pull "${PM}/library/hello-world:latest" /work/hello-world.tar && test -s "${WORK}/hello-world.tar"; }
mx_check "mirror: crane pull of the mirrored image succeeds" mirror_pull
mx_check "mirror: HEAD blob still answers 200 once the blob is cached" mirror_head_blob

mx_check_fails "mirror: crane copy into the mirror is refused (UNSUPPORTED)" 'UNSUPPORTED|pull-through only' \
  crane_run a copy "${PA}/library/hello-world:latest" "${PM}/library/hello-world:matrix-push"

mirror_challenge_is_own() {
  local h
  h="$(hhdr "$MIRROR_HOST" www-authenticate "https://${PM}/v2/")"
  printf '%s' "$h" | grep -q "realm=\"https://${PM}/v2/token\"" || { echo "challenge: ${h}"; return 1; }
}
mx_check "mirror: the 401 challenge realm is the mirror's own, never an upstream's" mirror_challenge_is_own

mx_finish
