#!/usr/bin/env bash
# crane (go-containerregistry) against kurra's OCI mirror on :8081
# (UP-OCI HEAD routes, push refusal, no upstream challenge relay,
# digest-verified pulls). The mirror's upstream is the throwaway
# kurra-matrix-registry the stack seeds with library/hello-world, so there
# is no external registry traffic. With MX_STACK=dev the dev stack's own
# local-dev-registry upstream is used instead (it must hold hello-world).
#   - HEAD on a manifest and on a blob answer 200 with the digest/length
#     headers and no body (crane digest / crane copy use HEAD first)
#   - `crane digest` (HEAD) agrees with the digest of the GET manifest
#   - `crane pull` of the image succeeds
#   - pushing to a mirror is refused (UNSUPPORTED), not proxied upstream
#   - kurra's 401 challenge points at kurra, never at an upstream realm
#   - a wrong password is rejected
# The Docker daemon is not used: a daemon pull would go to the host's own
# localhost:8081 rather than the stack under test.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

CRANE_IMG="gcr.io/go-containerregistry/crane:latest"
mx_pull "$CRANE_IMG"
mx_init

REF="localhost:8081/library/hello-world:latest"
CFG="$(mktemp -d)"
mx_on_exit "rm -rf '${CFG}'"
OCI="http://localhost:8081"
ACCEPT="application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

crane_run() {
  MX_ARGS=(-v "${CFG}:/cfg" -e DOCKER_CONFIG=/cfg)
  mx_client crane "$CRANE_IMG" "$@"
}
login() { crane_run auth login localhost:8081 -u x -p "${1:-$MX_TOKEN}"; }
curl_oci() { mx_curl -u "x:${MX_TOKEN}" "$@"; }

mx_check "kurra: unauthenticated /v2/ answers 401" mx_status 401 "${OCI}/v2/"
no_upstream_realm() {
  local h
  h="$(mx_header www-authenticate "${OCI}/v2/")"
  printf '%s' "$h" | grep -qi 'realm="http://localhost:8081/' || { echo "challenge: ${h}"; return 1; }
}
mx_check "kurra: the 401 challenge realm is kurra's own, not an upstream's" no_upstream_realm

mx_check "crane auth login stores the token as the registry password" login

head_manifest() {
  local h
  h="$(curl_oci -I -H "Accept: ${ACCEPT}" "${OCI}/v2/library/hello-world/manifests/latest")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^docker-content-digest: sha256:' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD manifest answers 200 with Docker-Content-Digest and Content-Length" head_manifest

head_manifest_no_body() {
  [ "$(curl_oci -I -H "Accept: ${ACCEPT}" -w '%{size_download}' -o /dev/null "${OCI}/v2/library/hello-world/manifests/latest")" = 0 ]
}
mx_check "mirror: HEAD manifest carries no body" head_manifest_no_body

digest_agrees() {
  local head get
  head="$(crane_run digest "$REF")"
  get="$(crane_run manifest "$REF" | { if command -v sha256sum >/dev/null; then sha256sum; else shasum -a 256; fi; } | awk '{print "sha256:" $1}')"
  [ "$head" = "$get" ] || { echo "HEAD digest ${head} != sha256(GET manifest) ${get}"; return 1; }
}
mx_check "crane digest (HEAD) matches the sha256 of the GET manifest" digest_agrees

head_blob() {
  local cfgdigest h
  cfgdigest="$(crane_run manifest "$REF" | jq -r '.config.digest')"
  h="$(curl_oci -I "${OCI}/v2/library/hello-world/blobs/${cfgdigest}")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "mirror: HEAD blob answers 200 with Content-Length" head_blob

pull() { crane_run pull "$REF" /cfg/hello-world.tar && test -s "${CFG}/hello-world.tar"; }
mx_check "crane pull of the mirrored image succeeds" pull
mx_check "crane digest still agrees after the blobs are cached" digest_agrees
mx_check "mirror: HEAD blob still answers 200 once the blob is cached" head_blob

mx_check_fails "crane copy into the mirror is refused (UNSUPPORTED)" 'UNSUPPORTED|pull-through only' \
  crane_run copy "$REF" "localhost:8081/library/hello-world:matrix-push"

bad_login() { login "wrong-password" && crane_run digest "$REF"; }
mx_check_fails "crane with a wrong password is rejected (401)" '401|UNAUTHORIZED|unauthorized' bad_login

mx_finish
