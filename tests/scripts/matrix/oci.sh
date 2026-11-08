#!/usr/bin/env bash
# Real Docker clients against kurra's Docker registries, which are addressed by
# hostname (<slug>.kurra.test on the registry listener): crane, skopeo, a Docker
# daemon with the classic image store, a Docker daemon with the containerd image
# store, and the OCI Distribution conformance suite. Each run creates three
# hosted registries and two mirrors (one with an upstream credential) of a
# throwaway fake registry whose blobs sit on a second host name; the stack also
# seeds one mirror, matrix-registry, of a throwaway registry that holds
# library/hello-world. Nothing reaches an external registry.
#   login: an unauthenticated /v2/ is 401 with a challenge whose realm is the
#     registry's own host; `crane auth login` stores the token as the password
#     for that host; a wrong password and another kind of token are refused
#   publish and pull: crane and skopeo push, crane, skopeo and docker pull; the
#     digest never changes on the way; HEAD on a manifest and a blob answers
#     with the digest and length; the registry's own host is in the references
#     the clients print (`crane digest --full-ref`, docker's RepoDigests) and in
#     the 401 realm
#   writes: pushing the same image twice changes nothing; another image under
#     the same tag moves the tag and the first digest still serves its original
#     bytes; strict mode refuses a repository no reservation covers (also with
#     docker push) until a prefix is reserved; the protocol has no yank or
#     deprecate, deleting a tag unlists it and leaves the digest pullable;
#     an oversize blob is 413 and so is an oversize manifest
#   removal: an administrator's removal makes a pinned pull fail (crane and both
#     docker stores) and the digest cannot be pushed again until the restore
#     brings the image back; removing and restoring a registry does the same
#   isolation: the same repository in two hosted registries is two independent
#     images; a reader token pulls but cannot push (DENIED)
#   mirrors: pulls with and without an upstream credential (the credential goes
#     to the upstream's token endpoint and never to the host its blobs redirect
#     to); a repository a reservation covers is a 403 on every mirror, cached
#     layers and manifests included, while a repository that was only hosted is
#     not (the reference carries its own host, so the ever-hosted record does
#     not feed the deny list); a mirror takes no pushes
#   build info: an image published with BuildKit attestations is pulled through
#     a mirror that fetches (crane) and one that reads only what clients pulled
#     (both Docker stores); the first reads the pulled platform's provenance
#     from the upstream, the second reads what the containerd store pulled
#     through it and never asks the upstream for what the classic store did not
#   conformance: the OCI Distribution v1.1 suite (pull, push, content discovery,
#     content management) against a hosted registry
#   delivery mode: crane, skopeo, oras, podman, ctr (containerd) and both
#     Docker stores pull a hosted image and a mirrored one without touching
#     storage in proxy mode; in redirect mode a blob GET answers 307 to a
#     presigned URL (manifests and tags stream), the clients follow it with no
#     Authorization and the blob hashes to its digest
# The Docker daemons run in privileged containers (docker:dind) of their own;
# every client runs in a container with the stack's wildcard certificate as its
# trust root. The registries are removed on exit and the isolated stack
# afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

CRANE_IMG="gcr.io/go-containerregistry/crane:latest"
SKOPEO_IMG="quay.io/skopeo/stable:latest"
DIND_IMG="docker:dind"
CONF_IMG="${OCI_CONFORMANCE_IMAGE:-ghcr.io/opencontainers/distribution-spec/conformance:v1.1.0}"
PY_IMG="python:3-alpine"
mx_pull "$CRANE_IMG"
mx_pull "$SKOPEO_IMG"
mx_pull "$DIND_IMG"
mx_pull "$CONF_IMG"
mx_pull "$PY_IMG"
mx_init

HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
HOSTREG_DOMAIN="kurra.test"
CA="${MX_CA_BUNDLE}" # the registry listener's certificate and the storage proxy's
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
SC="mxoc${RUNID}"
SM1="mxom${RUNID}"
SM2="mxon${RUNID}"
SM3="mxop${RUNID}"
MIRROR_HOST="matrix-registry.${HOSTREG_DOMAIN}"
# Repository-name prefixes, unique per run so earlier runs' reservations never
# overlap.
TP="team${RUNID}"      # reserved on registry A: the images the clients push
RP="resv${RUNID}"      # served by the fake upstream, later reserved on A
EP="evh${RUNID}"       # served by the fake upstream, later hosted on B
UP="up${RUNID}"        # served by the fake upstream
BP="bi${RUNID}"        # served by the fake upstream with BuildKit attestations
CP="conf${RUNID}"      # reserved on A for the conformance suite
STP="strict${RUNID}"   # strict-mode refusal on C, then reserved
UPUSER="mxuser"
UPSECRET="matrix-upstream-secret"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# --------------------------------------------------------- fake upstream
FAKE_CT="kurra-matrix-fakeoci-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-oci-registry.py:/fake.py:ro" \
  "$PY_IMG" python /fake.py 8080 8081 "$UPUSER" "$UPSECRET" \
  "${UP}/anon" "${UP}/cred" "${RP}/app" "${EP}/app" "${BP}/fetch+att" "${BP}/cd+att" "${BP}/classic+att" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake registry did not start"
# The blobs are redirected to the host gateway's address rather than its name,
# a different host name from the one the registry is reached by, as a registry
# behind a CDN redirects.
GATEWAY_IP="$(docker exec kurra-matrix-kurra getent ahostsv4 host.docker.internal | awk 'NR == 1 {print $1}')"
[ -n "$GATEWAY_IP" ] || fail_setup "could not resolve host.docker.internal from the stack"
curl -sf -o /dev/null -X PUT -d "http://${GATEWAY_IP}:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake registry"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
fake_digest() { curl -sf "http://localhost:${FAKE_PORT}/__digests/$1" | jq -r --arg k "$2" '.[$k] // empty'; } # REPO KEY
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

CRED="$(mx_api -X POST -d "{\"name\":\"mx-oci-cred-${RUNID}\",\"scheme\":\"basic\",\"username\":\"${UPUSER}\",\"secret\":\"${UPSECRET}\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "creating the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"

create_registry() { # BODY ID_VAR HOST_VAR
  local out id host
  out="$(mx_api -X POST -d "$1" "${T}/registries")"
  id="$(printf '%s' "$out" | jq -r '.id // empty')"
  host="$(printf '%s' "$out" | jq -r '.hostname // empty')"
  if [ -z "$id" ] || [ -z "$host" ]; then
    fail_setup "creating a registry answered: ${out} (the stack needs KURRA_REGISTRY_BASE_DOMAIN: make test-clients-stack-up)"
  fi
  mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/registries/${id}"
  printf -v "$2" '%s' "$id"
  printf -v "$3" '%s' "$host"
}

REG_A="" HA="" REG_B="" HB="" REG_C="" HC="" REG_M1="" H1="" REG_M2="" H2="" REG_M3="" H3=""
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}" REG_A HA
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}" REG_B HB
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"hosted\",\"slug\":\"${SC}\"}" REG_C HC
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"mirror\",\"slug\":\"${SM1}\",\"upstream_url\":\"${UPSTREAM_URL}\"}" REG_M1 H1
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"mirror\",\"slug\":\"${SM2}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" REG_M2 H2
# Reads build provenance only from what clients pulled through it.
create_registry "{\"ecosystem\":\"docker\",\"kind\":\"mirror\",\"slug\":\"${SM3}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"settings\":{\"build_info\":\"cache\"}}" REG_M3 H3

admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status
reserve() { admin POST "${T}/registries/$1/reservations" "{\"pattern\":\"$2\"}"; } # REGISTRY PREFIX -> status
# Registry A is strict with its prefixes reserved; B takes any name (it holds
# names A also uses); C stays strict with nothing reserved.
for p in "$TP" "$CP"; do
  [ "$(reserve "$REG_A" "$p")" = 201 ] || fail_setup "reserve ${p} on ${SA}"
done
[ "$(admin PATCH "${T}/registries/${REG_B}" '{"strict_mode":false}')" = 200 ] || fail_setup "turning strict mode off on ${SB}"

PA="${HA}:${HOSTREG_PORT}"
PB="${HB}:${HOSTREG_PORT}"
PC="${HC}:${HOSTREG_PORT}"
P1="${H1}:${HOSTREG_PORT}"
P2="${H2}:${HOSTREG_PORT}"
P3="${H3}:${HOSTREG_PORT}"
PM="${MIRROR_HOST}:${HOSTREG_PORT}"
echo "setup: hosted ${PA}, ${PB}, ${PC}; mirrors ${P1}, ${P2}, ${P3}, ${PM}"

RO="$(mx_mint_token "kurra-matrix-ro-${MX_RUN}" pull)"
RO_TOKEN="$(printf '%s' "$RO" | jq -r '.plaintext // empty')"
RO_ID="$(printf '%s' "$RO" | jq -r '.sp // empty')"
[ -n "$RO_TOKEN" ] || fail_setup "could not mint a reader token"
mx_on_exit "mx_drop_principal ${RO_ID}"

# ---------------------------------------------------------------- fixtures
mkdir -p "$WORK/layer" "$WORK/layer2" "$WORK/bigl"
printf 'hello from the matrix %s\n' "$RUNID" >"$WORK/layer/hello.txt"
tar -C "$WORK/layer" -cf "$WORK/layer.tar" hello.txt
printf 'another image %s\n' "$RUNID" >"$WORK/layer2/hello.txt"
tar -C "$WORK/layer2" -cf "$WORK/layer2.tar" hello.txt
dd if=/dev/urandom of="$WORK/bigl/big.bin" bs=1024 count=2048 2>/dev/null
tar -C "$WORK/bigl" -cf "$WORK/big.tar" big.bin
dd if=/dev/urandom of="$WORK/big-manifest.json" bs=1024 count=5120 2>/dev/null

# ----------------------------------------------------------------- helpers
cfg() { echo "${WORK}/cfg-$1"; } # NAME -> a docker config directory
HOST_ARGS=()
for h in "$HA" "$HB" "$HC" "$H1" "$H2" "$H3" "$MIRROR_HOST"; do
  HOST_ARGS+=(--add-host "${h}:host-gateway")
done
# start_holder NAME: a container in whose network namespace every registry
# hostname points at the host and localhost:443 (storage.local.kurra.dev) is
# forwarded to the storage proxy, where a registry in redirect delivery mode
# sends blob reads. Clients join it.
start_holder() {
  docker run -d --name "$1" --label "kurra-matrix=${MX_RUN}" "${HOST_ARGS[@]}" \
    --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
      socat TCP-LISTEN:443,fork,reuseaddr TCP:host.docker.internal:'"${MX_PORT_STORAGE}"' &
      wait' >/dev/null || fail_setup "could not start the network holder ${1}"
}
OCI_NS="kurra-matrix-ocins-${MX_RUN}"
start_holder "$OCI_NS"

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
expect_status() { # EXPECTED CMD...: CMD prints a status
  local want="$1" got
  shift
  got="$("$@")"
  [ "$got" = "$want" ] || { echo "expected ${want}, got ${got} from: $*"; return 1; }
}
ACCEPT="application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
AUTHH=(-u "matrix:${MX_TOKEN}")
digest_of() { crane_run a digest "$1"; }               # REF
manifest_sha() { crane_run a manifest "$1" | sha256_stdin; } # REF: sha256 of the bytes served
remove_image() { # REGISTRY REPO REFERENCE -> status
  admin POST "${T}/registries/$1/docker-images/remove" "{\"repository\":\"$2\",\"reference\":\"$3\",\"reason\":\"matrix\"}"
}
restore_image() { # REGISTRY REPO DIGEST -> status
  admin POST "${T}/registries/$1/docker-images/restore" "{\"repository\":\"$2\",\"digest\":\"$3\"}"
}

# ------------------------------------------------------------------ checks
registries_listed() {
  mx_api "${T}/registries?ecosystem=docker" | jq -e --arg a "$SA" --arg b "$SB" --arg c "$SC" --arg m "$SM1" --arg n "$SM2" '
    [.data[] | select(.ecosystem == "docker") | {key: .slug, value: {kind: .kind, host: .hostname}}] | from_entries
    | (.[$a].kind == "hosted") and (.[$b].kind == "hosted") and (.[$c].kind == "hosted")
    and (.[$m].kind == "mirror") and (.[$n].kind == "mirror") and (.["matrix-registry"].kind == "mirror")
    and ([.[$a].host, .[$b].host, .[$c].host, .[$m].host, .[$n].host, .["matrix-registry"].host] | all(endswith(".kurra.test")))' >/dev/null
}
mx_check "three hosted registries and three mirrors exist through the admin API, each with its own hostname" registries_listed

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
for p in "$PB" "$PC" "$P1" "$P2" "$PM"; do
  login a "$p" "$MX_TOKEN" >/dev/null 2>&1 || fail_setup "login to ${p}"
done
bad_login() { login bad "$PA" "wrong-password" && crane_run bad ls "${PA}/${TP}/app"; }
mx_check_fails "a wrong password is rejected (401)" '401|UNAUTHORIZED|unauthorized' bad_login

# ------------------------------------------------------------ strict mode
SPFX="${PC}/${STP}"
strict_push() { crane_run a append -f /work/layer.tar -t "${SPFX}/app:v1"; }
mx_check_fails "strict mode refuses a push to a repository no reservation covers (DENIED)" 'DENIED|strict mode' strict_push
strict_message() {
  local out
  out="$(strict_push 2>&1 || true)"
  printf '%s' "$out" | grep -Eqi "no reservation of this registry covers the repository \"${STP}/app\"" || { echo "$out"; return 1; }
}
mx_check "the refusal names the repository and strict mode" strict_message
strict_stored_nothing() { hstatus "$HC" 404 "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PC}/v2/${STP}/app/manifests/v1"; }
mx_check "the refused push stored nothing" strict_stored_nothing
mx_check "reserving the prefix on the strict registry answers 201" expect_status 201 reserve "$REG_C" "$STP"
mx_check "after the reservation the same push succeeds" strict_push
strict_sibling() { crane_run a append -f /work/layer.tar -t "${PC}/${STP}-two/app:v1"; }
mx_check_fails "a name that only shares the prefix's letters is still refused" 'DENIED|strict mode' strict_sibling

# ----------------------------------------------------------------- hosted
APP="${PA}/${TP}/app"
push_new_image() { crane_run a append -f /work/layer.tar -t "${APP}:v1"; }
mx_check "crane append pushes a new image to a hosted registry" push_new_image
DIG1="$(digest_of "${APP}:v1" 2>/dev/null || true)"

pulled_digest_matches() {
  local pulled
  pulled="$(manifest_sha "${APP}:v1")"
  [ "$DIG1" = "$pulled" ] || { echo "HEAD digest ${DIG1} != sha256(GET manifest) ${pulled}"; return 1; }
}
mx_check "crane digest (HEAD) matches the sha256 of the GET manifest" pulled_digest_matches

pull_tar() { crane_run a pull "${APP}:v1" /work/pulled.tar && test -s "${WORK}/pulled.tar"; }
mx_check "crane pull of the pushed image succeeds" pull_tar

tags_listed() { [ "$(crane_run a ls "$APP" | tr '\n' ' ')" = "v1 " ]; }
mx_check "crane ls lists the pushed tag" tags_listed

address_in_reference() {
  local ref
  ref="$(crane_run a digest --full-ref "${APP}:v1")"
  [ "$ref" = "${APP}@${DIG1}" ] || { echo "full reference: ${ref}"; return 1; }
}
mx_check "the printed reference carries the registry's own host" address_in_reference

head_manifest() {
  local h
  h="$(hc "$HA" -I "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PA}/v2/${TP}/app/manifests/v1")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^docker-content-digest: sha256:' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "HEAD manifest answers 200 with Docker-Content-Digest and Content-Length" head_manifest

head_blob() {
  local d h
  d="$(crane_run a manifest "${APP}:v1" | jq -r '.layers[0].digest')"
  h="$(hc "$HA" -I "${AUTHH[@]}" "https://${PA}/v2/${TP}/app/blobs/${d}")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "HEAD blob answers 200 with Content-Length" head_blob

blob_range() {
  local d part
  d="$(crane_run a manifest "${APP}:v1" | jq -r '.layers[0].digest')"
  part="$(hc "$HA" "${AUTHH[@]}" -H 'Range: bytes=0-3' -w ' %{http_code}' "https://${PA}/v2/${TP}/app/blobs/${d}" | tail -c 5)"
  [ "$part" = " 206" ] || { echo "ranged blob read answered ${part}"; return 1; }
}
mx_check "a ranged blob read is a 206" blob_range

skopeo_pull() {
  skopeo_run a copy --authfile /cfg/config.json "docker://${APP}:v1" dir:/work/skopeo-out
  test -s "${WORK}/skopeo-out/manifest.json"
}
mx_check "skopeo copies the pushed image out of the registry" skopeo_pull

skopeo_digest_same() {
  [ "$(sha256_stdin <"${WORK}/skopeo-out/manifest.json")" = "$DIG1" ] || { echo "skopeo's manifest hashes differently from ${DIG1}"; return 1; }
}
mx_check "the manifest skopeo copied out hashes to the pushed digest" skopeo_digest_same

skopeo_push() {
  skopeo_run a copy --authfile /cfg/config.json dir:/work/skopeo-out "docker://${PA}/${TP}/from-skopeo:v1"
  crane_run a digest "${PA}/${TP}/from-skopeo:v1" | grep -q '^sha256:'
}
mx_check "skopeo pushes an image into the registry" skopeo_push

copy_from_mirror() {
  local src dst
  src="$(crane_run a digest "${PM}/library/hello-world:latest")"
  crane_run a copy "${PM}/library/hello-world:latest" "${PA}/${TP}/hello-world:latest"
  dst="$(crane_run a digest "${PA}/${TP}/hello-world:latest")"
  [ "$src" = "$dst" ] || { echo "source ${src} != copy ${dst}"; return 1; }
}
mx_check "crane copy from the mirror into a hosted registry keeps the digest" copy_from_mirror

published_audited() {
  mx_api "${T}/audit-events?limit=200" | jq -e --arg r "docker/${SA}/${TP}/app@v1" 'any(.data[]; .action == "hosted.publish" and .artifact == $r)' >/dev/null
}
mx_check "the push is recorded in the audit log" published_audited

# ----------------------------------------------------- duplicate publish
repush_same() { crane_run a push /work/pulled.tar "${APP}:v1"; }
mx_check "pushing the same image again to the same tag succeeds" repush_same
same_after_repush() { [ "$(digest_of "${APP}:v1")" = "$DIG1" ] && [ "$(manifest_sha "${APP}@${DIG1}")" = "$DIG1" ]; }
mx_check "the digest and the served bytes are unchanged after the repeat push" same_after_repush
repush_tags() { [ "$(crane_run a ls "$APP" | tr '\n' ' ')" = "v1 " ]; }
mx_check "the tag list is unchanged after the repeat push" repush_tags

move_tag() { crane_run a append -f /work/layer2.tar -t "${APP}:v1"; }
mx_check "another image pushed under the same tag is accepted: tags are mutable" move_tag
DIG2="$(digest_of "${APP}:v1" 2>/dev/null || true)"
tag_moved() { [ -n "$DIG2" ] && [ "$DIG2" != "$DIG1" ]; }
mx_check "the tag now names the other image" tag_moved
original_bytes_kept() { [ "$(manifest_sha "${APP}@${DIG1}")" = "$DIG1" ]; }
mx_check "the first image's digest still serves its original bytes" original_bytes_kept
restore_tag() { crane_run a tag "${APP}@${DIG1}" v1 && [ "$(digest_of "${APP}:v1")" = "$DIG1" ]; }
mx_check "the tag can be pointed back at the first image by digest" restore_tag

# ---------------------------------------------- unlist: delete a tag only
unlist_tag() {
  crane_run a tag "${APP}@${DIG1}" old
  crane_run a delete "${APP}:old"
  [ "$(crane_run a ls "$APP" | grep -c '^old$')" = 0 ]
}
mx_check "deleting a tag unlists it from the tag list" unlist_tag
unlisted_still_pullable() { [ "$(manifest_sha "${APP}@${DIG1}")" = "$DIG1" ] && [ "$(digest_of "${APP}:v1")" = "$DIG1" ]; }
mx_check "the image stays pullable by digest and by its other tag after the tag was deleted" unlisted_still_pullable
no_deprecate_route() { hstatus "$HA" 405 -X PATCH "${AUTHH[@]}" "https://${PA}/v2/${TP}/app/manifests/v1"; }
mx_check "the protocol has no deprecate: a write method the spec does not define is refused (405)" no_deprecate_route

# -------------------------------------------------- independent registries
IMG_B="${PB}/${TP}/app"
push_to_b() { crane_run a append -f /work/layer2.tar -t "${IMG_B}:v1"; }
mx_check "the same repository name in a second hosted registry takes its own image" push_to_b
independent() {
  local a b
  a="$(digest_of "${APP}:v1")"
  b="$(digest_of "${IMG_B}:v1")"
  [ "$a" = "$DIG1" ] && [ "$b" != "$a" ] && [ "$(crane_run a ls "$IMG_B" | tr '\n' ' ')" = "v1 " ] \
    || { echo "A ${a}, B ${b}, A was ${DIG1}"; return 1; }
}
mx_check "the same name in two hosted registries is two independent images" independent
mx_check_fails "an image of one hosted registry is a miss in the other" 'MANIFEST_UNKNOWN|NAME_UNKNOWN|not found|404' \
  crane_run a manifest "${PB}/${TP}/from-skopeo:v1"
cross_registry_blob() {
  local d
  d="$(crane_run a manifest "${PA}/${TP}/from-skopeo:v1" | jq -r '.layers[0].digest')"
  crane_run a blob "${PB}/${TP}/from-skopeo@${d}"
}
mx_check_fails "a blob of one hosted registry is not served by another" '404|BLOB_UNKNOWN|NAME_UNKNOWN|not found' cross_registry_blob

# ------------------------------------------------------------ permissions
login ro "$PA" "$RO_TOKEN" >/dev/null 2>&1 || fail_setup "reader login"
ro_pull() { crane_run ro manifest "${APP}:v1" >/dev/null; }
mx_check "a reader token pulls" ro_pull
ro_push() { crane_run ro append -f /work/layer.tar -t "${APP}:ro"; }
mx_check_fails "a reader token cannot push (DENIED)" 'DENIED|403|insufficient permission' ro_push

# ---------------------------------------------------------------- oversize
big_blob() { crane_run a append -f /work/big.tar -t "${PA}/${TP}/big:v1"; }
mx_check_fails "an oversize layer (~2 MiB, the stack sets 1 MiB) is rejected with 413" 'SIZE_INVALID|413|exceeds' big_blob
big_not_stored() { hstatus "$HA" 404 "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PA}/v2/${TP}/big/manifests/v1"; }
mx_check "the rejected oversize push stored no manifest" big_not_stored
big_manifest() {
  hc "$HA" -o /dev/null -w '%{http_code}' -X PUT "${AUTHH[@]}" -H 'Content-Type: application/vnd.oci.image.manifest.v1+json' \
    --data-binary "@${WORK}/big-manifest.json" "https://${PA}/v2/${TP}/bigmanifest/manifests/v1"
}
mx_check "an oversize manifest (5 MiB, the limit is 4 MiB) is rejected with 413" expect_status 413 big_manifest

# ----------------------------------------------- remove one image, restore
RM="${PA}/${TP}/rm"
mx_check "push the image used for removal" crane_run a append -f /work/layer2.tar -t "${RM}:v1"
RMD="$(digest_of "${RM}:v1" 2>/dev/null || true)"
mx_check "an administrator's removal of the image answers 200" expect_status 200 remove_image "$REG_A" "${TP}/rm" v1
removed_pinned_fails() { crane_run a manifest "${RM}@${RMD}"; }
mx_check_fails "a pull pinned to the removed digest fails (MANIFEST_UNKNOWN)" 'MANIFEST_UNKNOWN|not found|404' removed_pinned_fails
removed_tag_fails() { crane_run a manifest "${RM}:v1"; }
mx_check_fails "a pull by the removed tag fails too" 'MANIFEST_UNKNOWN|not found|404|NAME_UNKNOWN' removed_tag_fails
repush_removed() { crane_run a append -f /work/layer2.tar -t "${RM}:v1"; }
mx_check_fails "the removed image cannot be pushed again (DENIED, tombstoned digest)" 'DENIED|409|removed' repush_removed
mx_check "restoring the image answers 200" expect_status 200 restore_image "$REG_A" "${TP}/rm" "$RMD"
restored_pull() { [ "$(digest_of "${RM}:v1")" = "$RMD" ] && crane_run a pull "${RM}:v1" /work/restored.tar; }
mx_check "after the restore the pinned image and its tag pull again" restored_pull

# ------------------------------------------------ remove one whole registry
removed_registry_404() {
  [ "$(admin DELETE "${T}/registries/${REG_A}")" = 204 ] || { echo "remove did not answer 204"; return 1; }
  hstatus "$HA" 404 "${AUTHH[@]}" "https://${PA}/v2/${TP}/app/manifests/v1"
}
mx_check "an admin removal of the registry makes it a 404 at once" removed_registry_404
registry_restore_brings_back() {
  [ "$(admin POST "${T}/registries/${REG_A}/restore")" = 200 ] || { echo "restore did not answer 200"; return 1; }
  crane_run a manifest "${APP}:v1" >/dev/null
}
mx_check "the restore route brings the registry back with its content" registry_restore_brings_back

# ------------------------------------------------------------ Docker daemons
# daemon NAME: the container running that docker daemon.
daemon_name() { echo "kurra-matrix-dind-$1-${MX_RUN}"; }
dk() { # MODE ARGS...: the docker CLI of that mode's daemon
  local m="$1"
  shift
  docker exec "$(daemon_name "$m")" docker "$@"
}
start_daemon() { # MODE (classic|containerd)
  local mode="$1" ns name snapshotter=false
  ns="kurra-matrix-dindns-${mode}-${MX_RUN}"
  name="$(daemon_name "$mode")"
  start_holder "$ns"
  if [ "$mode" = containerd ]; then snapshotter=true; fi
  docker run -d --privileged --name "$name" --label "kurra-matrix=${MX_RUN}" --network "container:${ns}" \
    -e DOCKER_TLS_CERTDIR= -e SSL_CERT_FILE=/ca.pem -v "${CA}:/ca.pem:ro" "$DIND_IMG" --feature "containerd-snapshotter=${snapshotter}" >/dev/null || return 1
  # The removal carries -v so the daemon's anonymous volume goes too.
  mx_on_exit "docker rm -f -v '${name}'"
  local i
  for i in $(seq 1 90); do
    docker exec "$name" docker info >/dev/null 2>&1 && break
    sleep 1
  done
  docker exec "$name" docker info >/dev/null 2>&1 || return 1
  for h in "$PA" "$PB" "$PC" "$P3" "$PM"; do
    docker exec "$name" sh -c "mkdir -p /etc/docker/certs.d/${h} && cp /ca.pem /etc/docker/certs.d/${h}/ca.crt"
  done
  dk "$mode" login "$PM" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 || true
  dk "$mode" login "$P3" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 || true
  dk "$mode" login "$PA" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1 &&
    dk "$mode" login "$PC" -u matrix -p "$MX_TOKEN" >/dev/null 2>&1
}

docker_checks() { # MODE
  local mode="$1" repo pfx img dd
  repo="${TP}/dk-${mode}"
  img="${PA}/${repo}:v1"
  pfx="dk${mode}${RUNID}"
  mx_check "docker (${mode} image store): the daemon starts and trusts the registry certificate" start_daemon "$mode"
  if ! dk "$mode" info >/dev/null 2>&1; then
    mx_skip "docker (${mode}) checks" "the daemon did not start"
    return
  fi
  store_is_expected() {
    if [ "$mode" = containerd ]; then
      dk "$mode" info -f '{{.DriverStatus}}' | grep -q 'io.containerd.snapshotter'
    else
      ! dk "$mode" info -f '{{.DriverStatus}}' | grep -q 'io.containerd.snapshotter'
    fi
  }
  mx_check "docker (${mode}): the daemon uses the ${mode} image store" store_is_expected

  build_image() { tar -C "$WORK/layer" -c hello.txt | docker exec -i "$(daemon_name "$mode")" docker import - "$1"; }
  mx_check "docker (${mode}): build an image to push" build_image "kurra-matrix/dk:${mode}"
  dk "$mode" tag "kurra-matrix/dk:${mode}" "$img" || true
  push_ok() { dk "$mode" push "$img" | tee "$WORK/dk-push-${mode}.out" | grep -q 'digest: sha256:'; }
  mx_check "docker (${mode}): docker push to a reserved prefix of a hosted registry succeeds" push_ok
  DDIG="$(grep -o 'sha256:[0-9a-f]\{64\}' "$WORK/dk-push-${mode}.out" | tail -1)"
  push_digest_matches() { [ -n "$DDIG" ] && [ "$(digest_of "$img")" = "$DDIG" ]; }
  mx_check "docker (${mode}): the digest docker printed is the one the registry serves" push_digest_matches
  pull_back() { dk "$mode" rmi "$img" >/dev/null && dk "$mode" pull "$img" >/dev/null; }
  mx_check "docker (${mode}): docker pull brings the image back after it was removed locally" pull_back
  prefix_shown() {
    dk "$mode" image inspect "$img" -f '{{json .RepoDigests}}' | grep -q "${PA}/${repo}@${DDIG}" || {
      dk "$mode" image inspect "$img" -f '{{json .RepoDigests}}'
      return 1
    }
  }
  mx_check "docker (${mode}): the pulled image's RepoDigests carry the registry's own host" prefix_shown
  listed_with_host() { dk "$mode" images --format '{{.Repository}}:{{.Tag}}' | grep -q "^${PA}/${repo}:v1$"; }
  mx_check "docker (${mode}): docker images lists the reference with the registry's own host" listed_with_host

  # Strict mode through docker: the daemon prints the registry's message.
  dk "$mode" tag "kurra-matrix/dk:${mode}" "${PC}/${pfx}/app:v1" || true
  strict_docker() { dk "$mode" push "${PC}/${pfx}/app:v1"; }
  mx_check_fails "docker (${mode}): docker push to a repository no reservation covers is refused" 'error from registry:.*strict mode|no reservation' strict_docker
  mx_check "docker (${mode}): reserving the prefix answers 201" expect_status 201 reserve "$REG_C" "$pfx"
  mx_check "docker (${mode}): after the reservation docker push succeeds" bash -c "docker exec '$(daemon_name "$mode")' docker push '${PC}/${pfx}/app:v1' | grep -q 'digest: sha256:'"

  # Removal and restore: a pinned pull fails, then works again.
  local rmref="${PA}/${TP}/dkrm-${mode}"
  dk "$mode" tag "kurra-matrix/dk:${mode}" "${rmref}:v1" || true
  dk "$mode" push "${rmref}:v1" >"$WORK/dk-rm-${mode}.out" 2>&1 || true
  dd="$(grep -o 'sha256:[0-9a-f]\{64\}' "$WORK/dk-rm-${mode}.out" | tail -1)"
  mx_check "docker (${mode}): an administrator's removal of the pushed image answers 200" expect_status 200 remove_image "$REG_A" "${TP}/dkrm-${mode}" v1
  dk "$mode" rmi "${rmref}:v1" >/dev/null 2>&1 || true
  removed_pull() { dk "$mode" pull "${rmref}@${dd}"; }
  mx_check_fails "docker (${mode}): a pull pinned to the removed digest fails" 'not found|manifest unknown|MANIFEST_UNKNOWN|404' removed_pull
  mx_check "docker (${mode}): the restore answers 200" expect_status 200 restore_image "$REG_A" "${TP}/dkrm-${mode}" "$dd"
  restored_pull_docker() { dk "$mode" pull "${rmref}@${dd}" >/dev/null; }
  mx_check "docker (${mode}): after the restore the pinned pull works" restored_pull_docker
}

docker_checks classic
docker_checks containerd

# -------------------------------------------------------------- build info
# The fake upstream publishes ${BP}/* as BuildKit does: an index of two
# platform images, each with an attestation manifest holding SLSA provenance.
BI_COMMIT="0123456789abcdef0123456789abcdef01234567"
build_info_of() { # REGISTRY REPO DIGEST -> that mirror's entry as JSON
  mx_api "${T}/oci-images/build-info?name=$2&digest=$3&registry_id=$1" | jq -c '.data[0] // empty'
}
await_build_state() { # REGISTRY REPO DIGEST STATE: the read is a background job
  local i got=""
  for i in $(seq 1 45); do
    got="$(build_info_of "$1" "$2" "$3" | jq -r '.state // empty')"
    [ "$got" = "$4" ] && return 0
    sleep 2
  done
  echo "build info state ${got:-absent}, want $4"
  build_info_of "$1" "$2" "$3"
  return 1
}
# upstream_asked REPO DIGEST: whether anything asked the upstream for that manifest.
upstream_asked() { fake_requests | jq -r '.[]' | grep -q "^index GET /v2/$1/manifests/$2 "; }
native_arch() { # MODE: the daemon's platform as the index names it
  case "$(dk "$1" info -f '{{.Architecture}}')" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
  esac
}

bi_pull() { crane_run a pull --platform linux/amd64 "${P1}/${BP}/fetch:v1" /work/bi-fetch.tar; }
mx_check "build info: crane pulls an attested image through a mirror that fetches build info" bi_pull
BI_FETCH="$(fake_digest "${BP}/fetch" amd64)"
mx_check "build info: the mirror reads the image's provenance" await_build_state "$REG_M1" "${BP}/fetch" "$BI_FETCH" fetched
bi_fields() {
  local j
  j="$(build_info_of "$REG_M1" "${BP}/fetch" "$BI_FETCH")"
  printf '%s' "$j" | jq -e --arg c "$BI_COMMIT" '
    .mode == "fetch" and .annotations.base_name == "alpine:3.23"
    and .annotations.source == "https://github.com/kurra-dev/matrix"
    and .attestation.source_repository == "https://github.com/kurra-dev/matrix"
    and .attestation.source_ref == $c and .attestation.source_path == "Dockerfile"
    and .attestation.subject_matches
    and (.attestation.dockerfile | startswith("FROM alpine:3.23"))
    and ([.attestation.materials[] | select(.frontend) | .ref] == ["docker/dockerfile:1"])' >/dev/null \
    || { echo "$j"; return 1; }
}
mx_check "build info: base image, source, commit, Dockerfile and frontend are what the build published" bi_fields
bi_fetched_upstream() { upstream_asked "${BP}/fetch" "$(fake_digest "${BP}/fetch" att-amd64)"; }
mx_check "build info: kurra itself fetched the attestation manifest the client never asked for" bi_fetched_upstream
bi_other_platform() { ! upstream_asked "${BP}/fetch" "$(fake_digest "${BP}/fetch" att-arm64)"; }
mx_check "build info: nothing is read for the platform nobody pulled" bi_other_platform

if dk containerd info >/dev/null 2>&1; then
  BI_ARCH="$(native_arch containerd)"
  bi_cd_pull() { dk containerd pull "${P3}/${BP}/cd:v1" >/dev/null; }
  mx_check "build info: the containerd image store pulls an attested image through a cache-only mirror" bi_cd_pull
  BI_CD="$(fake_digest "${BP}/cd" "$BI_ARCH")"
  mx_check "build info: a cache-only mirror reads the provenance the containerd store pulled through it" \
    await_build_state "$REG_M3" "${BP}/cd" "$BI_CD" fetched
  bi_cd_mode() { build_info_of "$REG_M3" "${BP}/cd" "$BI_CD" | jq -e '.mode == "cache" and .attestation.dockerfile != null' >/dev/null; }
  mx_check "build info: the entry says the mirror reads only what clients pulled" bi_cd_mode
else
  mx_skip "build info through the containerd image store" "the containerd daemon did not start"
fi

if dk classic info >/dev/null 2>&1; then
  BI_ARCH="$(native_arch classic)"
  bi_classic_pull() { dk classic pull "${P3}/${BP}/classic:v1" >/dev/null; }
  mx_check "build info: the classic image store pulls an attested image through a cache-only mirror" bi_classic_pull
  BI_CL="$(fake_digest "${BP}/classic" "$BI_ARCH")"
  # Past the first retry of a read that found nothing cached.
  sleep 35
  bi_classic_unread() {
    local s
    s="$(build_info_of "$REG_M3" "${BP}/classic" "$BI_CL" | jq -r '.state // empty')"
    case "$s" in pending | not_cached) ;; *) echo "state ${s:-absent}, want pending or not_cached"; return 1 ;; esac
    ! upstream_asked "${BP}/classic" "$(fake_digest "${BP}/classic" "att-${BI_ARCH}")" || { echo "the attestation manifest was fetched from the upstream"; return 1; }
  }
  mx_check "build info: a cache-only mirror never asks the upstream for what the classic store did not pull" bi_classic_unread
else
  mx_skip "build info through the classic image store" "the classic daemon did not start"
fi

# ----------------------------------------------------------------- mirrors
mirror_pull_ref() { crane_run a pull "$1" "/work/m-$(echo "$1" | tr '/:@' '___').tar"; } # REF
mx_check "mirror without a credential: crane pull of an image behind the upstream's token flow" mirror_pull_ref "${P1}/${UP}/anon:v1"
mx_check "mirror with a credential: crane pull of an image behind the upstream's token flow" mirror_pull_ref "${P2}/${UP}/cred:v1"
mirror_address() {
  local ref
  ref="$(crane_run a digest --full-ref "${P1}/${UP}/anon:v1")"
  case "$ref" in "${P1}/${UP}/anon@sha256:"*) ;; *) echo "full reference: ${ref}"; return 1 ;; esac
}
mx_check "mirror: the printed reference carries the mirror's own host" mirror_address
mirror_same_digest() {
  local a b
  a="$(digest_of "${P1}/${UP}/anon:v1")"
  b="$(manifest_sha "${P1}/${UP}/anon:v1")"
  [ "$a" = "$b" ] || { echo "HEAD ${a} != sha256(GET) ${b}"; return 1; }
}
mx_check "mirror: the digest of a pulled image agrees between HEAD and the served bytes" mirror_same_digest

no_auth_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -E "${UP}.*anon" | grep -q . || { echo "the mirror made no upstream requests:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep -E "${UP}.*anon" | grep -q 'auth=basic' || { echo "a credential reached the upstream for the anonymous mirror:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -E "token.*${UP}.*anon" | grep -q 'auth=none' || { echo "the anonymous token request carried an Authorization:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the mirror without a credential asked the upstream for an anonymous token and sent no credential" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -E "^index GET /token.*${UP}.*cred" | grep -q 'auth=basic' \
    || { echo "the token request carried no credential:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -E "^index GET /v2/${UP}/cred/blobs/" | grep -q 'auth=bearer-cred' \
    || { echo "the credentialed blob request was not made with the credentialed token:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent the credential to the upstream's token endpoint and used the token it earned" credential_seen
files_host_clean() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -q '^files GET /blob/' || { echo "no blob was fetched from the second host:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep '^files ' | grep -vq 'auth=none' || { echo "an Authorization header reached the host the blobs redirect to:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "no Authorization header ever reached the second host the upstream redirects blobs to" files_host_clean

mx_check_fails "mirror: crane copy into the mirror is refused (UNSUPPORTED)" 'UNSUPPORTED|pull-through only' \
  crane_run a copy "${PA}/${TP}/hello-world:latest" "${PM}/library/hello-world:matrix-push"
mirror_challenge_is_own() {
  local h
  h="$(hhdr "$MIRROR_HOST" www-authenticate "https://${PM}/v2/")"
  printf '%s' "$h" | grep -q "realm=\"https://${PM}/v2/token\"" || { echo "challenge: ${h}"; return 1; }
}
mx_check "mirror: the 401 challenge realm is the mirror's own, never an upstream's" mirror_challenge_is_own

head_mirror_manifest() {
  local h
  h="$(hc "$MIRROR_HOST" -I "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PM}/v2/library/hello-world/manifests/latest")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^docker-content-digest: sha256:' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD manifest answers 200 with Docker-Content-Digest and Content-Length" head_mirror_manifest
mirror_head_blob() {
  local d h
  d="$(crane_run a manifest "${PM}/library/hello-world:latest" | jq -r '.config.digest')"
  h="$(hc "$MIRROR_HOST" -I "${AUTHH[@]}" "https://${PM}/v2/library/hello-world/blobs/${d}")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD blob answers 200 with Content-Length" mirror_head_blob

# ------------------------------------- reserved prefix on every mirror
cache_reserved() { mirror_pull_ref "${P1}/${RP}/app:v1" && mirror_pull_ref "${P2}/${RP}/app:v1"; }
mx_check "the mirrors serve, and cache, a repository before it is reserved" cache_reserved
RPD="$(digest_of "${P1}/${RP}/app:v1" 2>/dev/null || true)"
RPL="$(crane_run a manifest "${P1}/${RP}/app:v1" 2>/dev/null | jq -r '.layers[0].digest // empty' || true)"
RES_JSON="$(mx_api -X POST -d "{\"pattern\":\"${RP}\"}" "${T}/registries/${REG_A}/reservations")"
RES_ID="$(printf '%s' "$RES_JSON" | jq -r '.id // empty')"
mx_check "reserving a prefix the mirrors serve answers 201" bash -c "[ -n '${RES_ID}' ]"
reservation_warns() { printf '%s' "$RES_JSON" | jq -e '[.warnings[]? | .code // .type // .kind // .] | tostring | test("public_prefix")' >/dev/null || { echo "$RES_JSON"; return 1; }; }
mx_check "the reservation response carries the public_prefix warning" reservation_warns
reserved_denied() {
  local h
  for h in "$H1" "$H2"; do
    hstatus "$h" 403 "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${h}:${HOSTREG_PORT}/v2/${RP}/app/manifests/v1" || return 1
    hstatus "$h" 403 "${AUTHH[@]}" "https://${h}:${HOSTREG_PORT}/v2/${RP}/app/tags/list" || return 1
  done
}
mx_check "every mirror answers 403 for a reserved prefix: tag manifest and tag list" reserved_denied
cached_denied() {
  [ -n "$RPD" ] && [ -n "$RPL" ] || { echo "nothing was cached before the reservation"; return 1; }
  hstatus "$H1" 403 "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${H1}:${HOSTREG_PORT}/v2/${RP}/app/manifests/${RPD}" || return 1
  hstatus "$H1" 403 "${AUTHH[@]}" "https://${H1}:${HOSTREG_PORT}/v2/${RP}/app/blobs/${RPL}"
}
mx_check "the manifest and the layer cached earlier are a 403 too" cached_denied
reserved_pull() { crane_run a pull "${P1}/${RP}/app:v1" /work/reserved.tar; }
mx_check_fails "crane pull through the mirror stops with a 403 for the reserved prefix" '403|DENIED' reserved_pull
lift() { [ -n "$RES_ID" ] && [ "$(admin DELETE "${T}/registries/${REG_A}/reservations/${RES_ID}")" = 204 ]; }
mx_check "lifting the reservation answers 204" lift
lifted_ok() { crane_run a manifest "${P1}/${RP}/app:v1" >/dev/null; }
mx_check "after the reservation is lifted the mirror serves the repository again" lifted_ok

# Only a reservation denies: a repository that was merely hosted is still served.
mx_check "host a repository on registry B that the upstream also serves" crane_run a append -f /work/layer.tar -t "${PB}/${EP}/app:v1"
hosted_not_denied() {
  crane_run a manifest "${P1}/${EP}/app:v1" >/dev/null && crane_run a pull "${P1}/${EP}/app:v1" /work/evh.tar
}
mx_check "the ever-hosted record does not feed the mirror deny list: the mirror still serves that repository" hosted_not_denied
ever_hosted_listed() { mx_api "${T}/ever-hosted?ecosystem=docker" | jq -e --arg n "${EP}/app" 'tostring | contains($n)' >/dev/null; }
mx_check "the repository is in the ever-hosted record" ever_hosted_listed
ever_hosted_release() { [ "$(admin DELETE "${T}/ever-hosted?ecosystem=docker&name=${EP}/app&confirm=true")" = 204 ]; }
mx_check "an administrator can release an ever-hosted repository (confirmed)" ever_hosted_release

# ------------------------------------------------------------ conformance
# conformance CATEGORY: the OCI Distribution suite, one category at a time in
# repositories of its own (a deleted manifest's digest cannot be pushed again).
conformance() {
  local cat="$1" flags=() c on ns
  for c in PULL PUSH CONTENT_DISCOVERY CONTENT_MANAGEMENT; do
    on=0
    [ "$c" = "$cat" ] && on=1
    flags+=(-e "OCI_TEST_${c}=${on}")
  done
  ns="$(printf '%s' "$cat" | tr 'A-Z_' 'a-z-')"
  mkdir -p "${WORK}/conf-${ns}"
  docker run --rm --label "kurra-matrix=${MX_RUN}" --network "container:${OCI_NS}" -v "${CA}:/ca.pem:ro" -e SSL_CERT_FILE=/ca.pem \
    -e "OCI_ROOT_URL=https://${PA}" -e OCI_USERNAME=matrix -e "OCI_PASSWORD=${MX_TOKEN}" \
    -e "OCI_NAMESPACE=${CP}/${ns}" -e "OCI_CROSSMOUNT_NAMESPACE=${CP}/${ns}-other" "${flags[@]}" \
    -e OCI_AUTOMATIC_CROSSMOUNT=true -e OCI_DELETE_MANIFEST_BEFORE_BLOBS=1 \
    -v "${WORK}/conf-${ns}:/report" -e OCI_REPORT_DIR=/report "$CONF_IMG" 2>&1 | tail -n 25
  return "${PIPESTATUS[0]}"
}
for cat in PULL PUSH CONTENT_DISCOVERY CONTENT_MANAGEMENT; do
  mx_check "the OCI Distribution conformance suite passes: ${cat}" conformance "$cat"
done

# ================================================================ delivery mode
# Hosted registry A (an image the Docker daemon pushed under ${TP}/dl) and the
# seeded matrix-registry mirror (hello-world, a real multi-platform image).
# Every pull starts from nothing local: a tarball or directory of its own, or
# a daemon whose copy of the image and its content was removed.
REG_MR="$(mx_registry_id mirror docker matrix-registry)"
mx_dlv_restore "$REG_A" "$REG_MR"
ORAS_IMG="ghcr.io/oras-project/oras:v1.3.0"
PODMAN_IMG="quay.io/podman/stable:latest"
mx_pull "$ORAS_IMG"
HOSTED_REF="${PA}/${TP}/dl:v1"
MIRROR_REF="${PM}/library/hello-world:latest"
DLV_DAEMON=classic
dl_publish() { # an image no daemon holds a copy of, pushed to the hosted registry
  local d
  d="$(daemon_name "$DLV_DAEMON")"
  printf 'delivery %s\n' "$RUNID" | docker exec -i "$d" sh -c 'cat >/tmp/dl.txt && tar -C /tmp -c dl.txt | docker import - kurra-matrix/dl:v1' >/dev/null || return 1
  dk "$DLV_DAEMON" tag kurra-matrix/dl:v1 "$HOSTED_REF" && dk "$DLV_DAEMON" push "$HOSTED_REF" >/dev/null
}
mx_check "delivery: an image pushed to the hosted registry for the pulls below" dl_publish
dl_layer() { crane_run a manifest "$1" | jq -r '.layers[0].digest'; }
dl_mirror_layer() { crane_run a manifest --platform linux/amd64 "$MIRROR_REF" | jq -r '.layers[0].digest'; }
DLV_HOSTED_LAYER="$(dl_layer "$HOSTED_REF" 2>/dev/null || true)"
DLV_MIRROR_LAYER="$(dl_mirror_layer 2>/dev/null || true)"
dl_known() { [ -n "$DLV_HOSTED_LAYER" ] && [ -n "$DLV_MIRROR_LAYER" ]; }
mx_check "delivery: the layer digests of both images are known" dl_known

dl_flush() { # MODE: the daemon forgets the image and its content
  local m="$1" d
  d="$(daemon_name "$m")"
  dk "$m" rmi -f "$HOSTED_REF" "$MIRROR_REF" kurra-matrix/dl:v1 >/dev/null 2>&1 || true
  dk "$m" builder prune -af >/dev/null 2>&1 || true
  docker exec "$d" sh -c 'ctr -a /var/run/docker/containerd/containerd.sock -n moby content ls -q 2>/dev/null | xargs -r ctr -a /var/run/docker/containerd/containerd.sock -n moby content rm >/dev/null 2>&1' || true
}
dl_docker() { # MODE REF
  dl_flush "$1"
  dk "$1" pull "$2" >/dev/null || return 1
  dk "$1" image inspect "$2" >/dev/null
}
dl_ctr() { # REF: containerd's own client, in the classic daemon's container
  local d ns
  d="$(daemon_name classic)"
  # containerd shares content between namespaces, so a blob any earlier pull
  # left in any namespace would not be downloaded again: empty them all.
  dl_flush classic
  docker exec "$d" sh -c 'a=/var/run/docker/containerd/containerd.sock
    for n in $(ctr -a $a namespaces ls -q); do
      ctr -a $a -n $n images ls -q | xargs -r ctr -a $a -n $n images rm >/dev/null 2>&1
      ctr -a $a -n $n content ls -q | xargs -r ctr -a $a -n $n content rm >/dev/null 2>&1
    done' || true
  ns="dl$RANDOM$RANDOM"
  # --local: the containerd inside newer dockerd has no streaming service,
  # which ctr 2's default transfer-service pull needs.
  docker exec -e SSL_CERT_FILE=/ca.pem "$d" ctr -a /var/run/docker/containerd/containerd.sock -n "$ns" \
    images pull --local --user "matrix:${MX_TOKEN}" --platform linux/amd64 "$1" >/dev/null
}
dl_crane() { crane_run a pull "$1" "/work/dl-crane-$RANDOM$RANDOM.tar" >/dev/null; }
dl_skopeo() { skopeo_run a copy "docker://$1" "dir:/work/dl-skopeo-$RANDOM$RANDOM" >/dev/null; }
dl_oras() { run_in "$ORAS_IMG" "" "$(cfg a)" copy "$1" --to-oci-layout "/work/dl-oras-$RANDOM$RANDOM:t" ${2:+--platform "$2"} >/dev/null; }
dl_podman() { # REF
  docker run --rm --privileged --label "kurra-matrix=${MX_RUN}" --network "container:${OCI_NS}" -v "${CA}:/ca.pem:ro" \
    -e SSL_CERT_FILE=/ca.pem "$PODMAN_IMG" podman --storage-driver=vfs pull --creds "matrix:${MX_TOKEN}" "$1" >/dev/null
}
mx_pull "$PODMAN_IMG" 2>/dev/null || true
DLV_PODMAN=1
docker image inspect "$PODMAN_IMG" >/dev/null 2>&1 || DLV_PODMAN=0
DLV_DOCKERS=()
for m in classic containerd; do
  dk "$m" info >/dev/null 2>&1 && DLV_DOCKERS+=("$m") || mx_skip "delivery: docker (${m} image store)" "the daemon did not start"
done

# dl_clients REGISTRY-ID-VAR-NAME MODE-CHECKER: run every client, with the
# given wrapper, against both images. Each client is "label|function|args".
dl_run_all() { # WRAPPER REG REF PLATFORM
  local wrapper="$1" reg="$2" ref="$3" platform="$4" what="hosted" m
  [ "$reg" = "$REG_MR" ] && what="mirrored"
  local mode="${wrapper#mx_dlv_}"
  mx_check "delivery ${mode}: crane pulls a ${what} image" "$wrapper" "$reg" dl_crane "$ref"
  mx_check "delivery ${mode}: skopeo copies a ${what} image" "$wrapper" "$reg" dl_skopeo "$ref"
  mx_check "delivery ${mode}: oras copies a ${what} image" "$wrapper" "$reg" dl_oras "$ref" "$platform"
  mx_check "delivery ${mode}: ctr (containerd) pulls a ${what} image" "$wrapper" "$reg" dl_ctr "$ref"
  if [ "$DLV_PODMAN" = 1 ]; then
    mx_check "delivery ${mode}: podman pulls a ${what} image" "$wrapper" "$reg" dl_podman "$ref"
  else
    mx_skip "delivery ${mode}: podman pulls a ${what} image" "${PODMAN_IMG} could not be pulled"
  fi
  for m in "${DLV_DOCKERS[@]}"; do
    mx_check "delivery ${mode}: docker (${m} image store) pulls a ${what} image" "$wrapper" "$reg" dl_docker "$m" "$ref"
  done
}
dl_run_all mx_dlv_proxy "$REG_A" "$HOSTED_REF" ""
dl_run_all mx_dlv_proxy "$REG_MR" "$MIRROR_REF" linux/amd64

dl_blob_url() { printf 'https://%s/v2/%s/blobs/%s' "$1" "$2" "$3"; } # HOSTPORT REPO DIGEST
dl_hget() { # HOST ARGS...: through the listener, following to the storage proxy
  local host="$1"
  shift
  hc "$host" -L --connect-to "${MX_STORAGE_HOST}:443:127.0.0.1:${MX_PORT_STORAGE}" "$@"
}
dl_307() { # REG HOST URL
  local got
  mx_delivery "$1" redirect || return 1
  got="$(hc "$2" -o /dev/null -w '%{http_code} %{redirect_url}' "${AUTHH[@]}" "$3")"
  case "$got" in
    "307 https://${MX_STORAGE_HOST}/"*) ;;
    *) echo "expected a 307 to https://${MX_STORAGE_HOST}/..., got: ${got%%\?*}"; return 1 ;;
  esac
}
dl_bytes() { # HOST URL DIGEST
  local got
  got="$(dl_hget "$1" "${AUTHH[@]}" "$2" | sha256_stdin)"
  [ "$got" = "$3" ] || { echo "bytes of $2 hash to ${got}, expected $3"; return 1; }
}
dl_streams() {
  hstatus "$HA" 200 "${AUTHH[@]}" -H "Accept: ${ACCEPT}" "https://${PA}/v2/${TP}/dl/manifests/v1" &&
    hstatus "$HA" 200 "${AUTHH[@]}" "https://${PA}/v2/${TP}/dl/tags/list" &&
    hstatus "$HA" 401 "$(dl_blob_url "$PA" "${TP}/dl" "$DLV_HOSTED_LAYER")"
}
mx_check "delivery redirect: the hosted blob answers 307 to storage" dl_307 "$REG_A" "$HA" "$(dl_blob_url "$PA" "${TP}/dl" "$DLV_HOSTED_LAYER")"
mx_check "delivery redirect: the mirror's blob answers 307 to storage" dl_307 "$REG_MR" "$MIRROR_HOST" "$(dl_blob_url "$PM" library/hello-world "$DLV_MIRROR_LAYER")"
mx_check "delivery redirect: the manifest and the tag list stream (200) and an unauthenticated blob GET is 401" dl_streams
mx_check "delivery redirect: the hosted blob's bytes through the redirect hash to its digest" dl_bytes "$HA" "$(dl_blob_url "$PA" "${TP}/dl" "$DLV_HOSTED_LAYER")" "$DLV_HOSTED_LAYER"
mx_check "delivery redirect: the mirror's blob bytes through the redirect hash to its digest" dl_bytes "$MIRROR_HOST" "$(dl_blob_url "$PM" library/hello-world "$DLV_MIRROR_LAYER")" "$DLV_MIRROR_LAYER"
dl_run_all mx_dlv_redirect "$REG_A" "$HOSTED_REF" ""
dl_run_all mx_dlv_redirect "$REG_MR" "$MIRROR_REF" linux/amd64

mx_finish
