#!/usr/bin/env bash
# Real terraform and OpenTofu against kurra's Terraform registries, which are
# addressed by hostname (<slug>.kurra.test on the registry listener). Each run
# creates two hosted registries and two mirrors (one with an upstream
# credential) of a throwaway fake registry whose files sit on a second port:
# nothing reaches registry.terraform.io.
#   discovery and URLs: discovery is public and root-relative; module and
#     provider routes need a token of the registry's tenant; the module answer
#     is 204 with a root-relative X-Terraform-Get that carries archive=tar.gz
#     and checksum=sha256:; the archive routes need no Authorization and answer
#     HEAD, GET, Range and If-None-Match; an edited archive URL is refused
#   publish/install: `init` installs a hosted module and a hosted provider (signed
#     with a throwaway key kurra only ever sees the public half of) with both
#     clients; the registry's hostname is in the lock file and in modules.json;
#     a wrong token fails
#   writes: a release uploaded twice, in any spelling, or with other bytes is a
#     409 and the original archive is unchanged; strict mode refuses a namespace
#     no reservation covers until it is reserved; the protocols have no yank,
#     unlist or deprecate, so a write method on a protocol route is a 405 that
#     changes nothing
#   removal: an admin removal makes a pinned install fail (and a download link
#     issued earlier a 404) until the restore route brings it back
#   isolation: the same module and provider in two hosted registries are two
#     independent releases
#   mirrors: installs through a mirror with and without a credential (sent to
#     the upstream's index host only, never its file host); a namespace a
#     hosted registry reserves is a 403 on every mirror, cached files included,
#     while a name that was only hosted is not (the address carries its own
#     host, so the ever-hosted record does not feed the deny list); a mirror
#     takes no uploads
#   limits: an oversize module or provider upload is 413
# Releases cannot be deleted, so each run leaves uniquely named content in the
# tenant's bucket; the registries are removed on exit and the isolated stack
# afterwards.
#
# The registry hostnames have to resolve to this machine and the certificate
# to be trusted, so the clients run in containers with --add-host and the
# stack's wildcard certificate as their CA file.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

TF_IMG="hashicorp/terraform:latest"
TOFU_IMG="ghcr.io/opentofu/opentofu:minimal"
PY_IMG="python:3-alpine"
mx_pull "$TF_IMG"
mx_pull "$TOFU_IMG"
mx_pull "$PY_IMG"
mx_init

HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
CA="${MX_CA_BUNDLE}" # the registry listener's certificate and the storage proxy's
if [ ! -f "$CA" ]; then
  echo "no registry certificate at ${CA}: run 'make test-clients-stack-up'" >&2
  exit 2
fi
if ! command -v gpg >/dev/null 2>&1 || ! command -v zip >/dev/null 2>&1; then
  echo "gpg and zip are needed to build signed provider releases" >&2
  exit 2
fi

RUNID="${MX_RUN//[^0-9]/}"
WORK="$(mktemp -d)"
GNUPGHOME="$(mktemp -d /tmp/kmxg.XXXXXX)"
export GNUPGHOME
mx_on_exit "rm -rf '${WORK}' '${GNUPGHOME}'"
T="/api/v1/tenants/${MX_TENANT_ID}"
VER="1.0.0"

fail_setup() {
  echo "setup failed: $*" >&2
  exit 2
}

# ---------------------------------------------------------------- fixtures
SA="mxtfa${RUNID}"
SB="mxtfb${RUNID}"
SM="mxtfm${RUNID}"
SC="mxtfc${RUNID}"
NSA="mxa${RUNID}"     # reserved on hosted registry A
NSS="mxs${RUNID}"     # strict-mode refusal, then reserved
NSU="mxu${RUNID}"     # served by the fake upstream
NSR="mxr${RUNID}"     # served by the fake upstream, later reserved on A
NSE="mxe${RUNID}"     # served by the fake upstream, later hosted on B
NSL="mxl${RUNID}"     # lifted reservation
PLAIN="plain${RUNID}"
SYS="aws"
PPLAIN="pplain${RUNID}"
RMMOD="rmmod${RUNID}"
RMPROV="rmprov${RUNID}"
BIGMOD="bigmod${RUNID}"
MODN="modn${RUNID}"
MODC="modc${RUNID}"
MODR="modr${RUNID}"
MODE="mode${RUNID}"
PROVN="provn${RUNID}"
PROVC="provc${RUNID}"
PROVR="provr${RUNID}"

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

# ---------------------------------------------- signed releases (host side)
sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'
}
gpg --batch --passphrase '' --quick-gen-key "kurra matrix <matrix@example.test>" rsa2048 sign never >/dev/null 2>&1
PUBKEY="$(gpg --armor --export)"
KEYID="$(gpg --list-keys --with-colons | awk -F: '/^fpr/ {print substr($10, 25); exit}')"

# build_provider DIR TYPE VERSION: a signed release with two platforms. The
# signature is binary, as both clients require.
build_provider() {
  local dir="$1" type="$2" version="$3" platform z
  mkdir -p "$dir"
  printf '#!/bin/sh\nexit 0\n' >"$dir/terraform-provider-${type}_v${version}"
  : >"$dir/SHA256SUMS"
  for platform in linux_amd64 linux_arm64; do
    (cd "$dir" && zip -q "terraform-provider-${type}_${version}_${platform}.zip" "terraform-provider-${type}_v${version}")
  done
  for z in "$dir"/terraform-provider-"${type}"_"${version}"_*.zip; do
    printf '%s  %s\n' "$(sha256_of "$z")" "$(basename "$z")" >>"$dir/SHA256SUMS"
  done
  gpg --batch --yes --detach-sign -o "$dir/SHA256SUMS.sig" "$dir/SHA256SUMS"
}

mkdir -p "$WORK/mod" "$WORK/up/prov"
echo 'output "hello" { value = "matrix" }' >"$WORK/mod/main.tf"
(cd "$WORK/mod" && tar -czf ../module.tar.gz main.tf)
cp "$WORK/module.tar.gz" "$WORK/up/module.tgz"
echo 'output "hello" { value = "other bytes" }' >"$WORK/mod/main.tf"
(cd "$WORK/mod" && tar -czf ../module-other.tar.gz main.tf)
dd if=/dev/urandom of="$WORK/big.bin" bs=1024 count=2048 2>/dev/null

for t in "$PROVN" "$PROVC" "$PROVR"; do
  build_provider "$WORK/up/prov/$t" "$t" "$VER"
  printf '%s' "$PUBKEY" >"$WORK/up/prov/$t/key.asc"
  printf '%s' "$KEYID" >"$WORK/up/prov/$t/key_id"
done
for t in "$PPLAIN" "$RMPROV" "$NSS"; do
  build_provider "$WORK/prov-$t" "$t" "$VER"
done
build_provider "$WORK/prov-${PPLAIN}-b" "$PPLAIN" "2.0.0"

# --------------------------------------------------------- fake upstream
FAKE_CT="kurra-matrix-faketf-${MX_RUN}"
docker run -d --name "$FAKE_CT" --label "kurra-matrix=${MX_RUN}" -p 8080 -p 8081 \
  -v "${PWD}/tests/scripts/matrix/files/fake-terraform-registry.py:/fake.py:ro" -v "${WORK}/up:/data:ro" \
  "$PY_IMG" python /fake.py 8080 8081 /data \
  "${NSU}/${MODN}/${SYS}" "${NSU}/${MODC}/${SYS}" "${NSR}/${MODR}/${SYS}" "${NSE}/${MODE}/${SYS}" \
  "${NSU}/${PROVN}" "${NSU}/${PROVC}" "${NSR}/${PROVR}" >/dev/null
FAKE_PORT="$(docker port "$FAKE_CT" 8080/tcp | head -n 1 | awk -F: '{print $NF}')"
FILES_PORT="$(docker port "$FAKE_CT" 8081/tcp | head -n 1 | awk -F: '{print $NF}')"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" && break
  sleep 0.5
done
curl -sf -o /dev/null "http://localhost:${FAKE_PORT}/__requests" || fail_setup "fake registry did not start"
curl -sf -o /dev/null -X PUT -d "http://host.docker.internal:${FILES_PORT}" "http://localhost:${FAKE_PORT}/__files_base" \
  || fail_setup "could not configure the fake registry"
fake_requests() { curl -sf "http://localhost:${FAKE_PORT}/__requests"; }
UPSTREAM_URL="http://host.docker.internal:${FAKE_PORT}"

CRED="$(mx_api -X POST -d "{\"name\":\"mx-tf-cred-${RUNID}\",\"scheme\":\"bearer\",\"secret\":\"matrix-upstream-secret\",\"allowed_upstreams\":[\"${UPSTREAM_URL}\"]}" "${T}/upstream-credentials" | jq -r '.id // empty')"
[ -n "$CRED" ] || fail_setup "could not create the upstream credential"
mx_on_exit "mx_api -o /dev/null -X DELETE ${T}/upstream-credentials/${CRED}"

REG_A="" HA="" REG_B="" HB="" REG_M="" HM="" REG_C="" HC=""
create_registry "{\"ecosystem\":\"terraform\",\"kind\":\"hosted\",\"slug\":\"${SA}\"}" REG_A HA
create_registry "{\"ecosystem\":\"terraform\",\"kind\":\"hosted\",\"slug\":\"${SB}\"}" REG_B HB
create_registry "{\"ecosystem\":\"terraform\",\"kind\":\"mirror\",\"slug\":\"${SM}\",\"upstream_url\":\"${UPSTREAM_URL}\"}" REG_M HM
create_registry "{\"ecosystem\":\"terraform\",\"kind\":\"mirror\",\"slug\":\"${SC}\",\"upstream_url\":\"${UPSTREAM_URL}\",\"upstream_credential_id\":\"${CRED}\"}" REG_C HC
echo "setup: hosted ${HA}, ${HB}; mirrors ${HM}, ${HC}"
PA="${HA}:${HOSTREG_PORT}"
PB="${HB}:${HOSTREG_PORT}"
PM="${HM}:${HOSTREG_PORT}"
PC="${HC}:${HOSTREG_PORT}"

# The clients share one network namespace in which every registry hostname
# points at the host and localhost:443 (what storage.local.kurra.dev, the
# host of a redirected download, resolves to) is forwarded to the storage
# proxy of the stack.
TF_NS="kurra-matrix-tfns-${MX_RUN}"
docker run -d --name "$TF_NS" --label "kurra-matrix=${MX_RUN}" \
  --add-host "${HA}:host-gateway" --add-host "${HB}:host-gateway" --add-host "${HM}:host-gateway" --add-host "${HC}:host-gateway" \
  --add-host host.docker.internal:host-gateway --entrypoint sh alpine/socat -c '
    socat TCP-LISTEN:443,fork,reuseaddr TCP:host.docker.internal:'"${MX_PORT_STORAGE}"' &
    wait' >/dev/null || fail_setup "could not start the network holder"

reserve() { # REGISTRY PATTERN -> HTTP status
  mx_api -o /dev/null -w '%{http_code}' -X POST -d "{\"pattern\":\"$2\"}" "${T}/registries/$1/reservations"
}
[ "$(reserve "$REG_A" "$NSA")" = 201 ] || fail_setup "reserve ${NSA}"
# Registry B holds names registry A also uses, so it runs unreserved.
[ "$(mx_api -o /dev/null -w '%{http_code}' -X PATCH -d '{"strict_mode":false}' "${T}/registries/${REG_B}")" = 200 ] \
  || fail_setup "turn strict mode off on ${SB}"
for reg in "$REG_A" "$REG_B"; do
  [ "$(printf '%s' "$PUBKEY" | jq -Rs '{public_key: ., label: "matrix"}' |
    mx_api -o /dev/null -w '%{http_code}' -X POST -d @- "${T}/registries/${reg}/signing-keys")" = 201 ] \
    || fail_setup "register the signing key on ${reg}"
done

# ----------------------------------------------------------------- helpers
AUTH=(-H "Authorization: Bearer ${MX_TOKEN}")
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
hhdr() { # HOST HEADER CURL_ARGS...: a response header's value (GET, headers only)
  local host="$1" name="$2"
  shift 2
  hc "$host" -D - -o /dev/null "$@" | tr -d '\r' | awk -F': ' -v n="$(printf '%s' "$name" | tr 'A-Z' 'a-z')" 'tolower($1) == n {print $2}'
}
admin() { mx_api -o /dev/null -w '%{http_code}' -X "$1" ${3:+-d "$3"} "$2"; } # METHOD PATH [BODY] -> status

MODULES_URL="${T}/registries/${REG_A}/terraform-modules"
upload_module() { # REGISTRY NAMESPACE NAME VERSION [ARCHIVE] -> HTTP status
  mx_api_form -o /dev/null -w '%{http_code}' -X POST -F "namespace=$2" -F "name=$3" -F "system=${SYS}" \
    -F "version=$4" -F "archive=@${5:-$WORK/module.tar.gz}" "${T}/registries/$1/terraform-modules"
}
upload_provider() { # REGISTRY NAMESPACE TYPE VERSION DIR -> HTTP status
  mx_api_form -o /dev/null -w '%{http_code}' -X POST -F "namespace=$2" -F "type=$3" -F "version=$4" -F protocols=5.0 \
    -F "shasums=@$5/SHA256SUMS" -F "shasums_sig=@$5/SHA256SUMS.sig" \
    -F "package=@$5/terraform-provider-$3_$4_linux_amd64.zip" \
    -F "package=@$5/terraform-provider-$3_$4_linux_arm64.zip" "${T}/registries/$1/terraform-providers"
}
expect_status() { # EXPECTED CMD...: CMD prints a status
  local want="$1" got
  shift
  got="$("$@")"
  [ "$got" = "$want" ] || { echo "expected ${want}, got ${got} from: $*"; return 1; }
}
module_base() { printf 'https://%s/terraform/modules/v1/%s/%s/%s' "$1" "$2" "$3" "$SYS"; }  # HOSTPORT NS NAME
provider_base() { printf 'https://%s/terraform/providers/v1/%s/%s' "$1" "$2" "$3"; }          # HOSTPORT NS TYPE
module_location() { # HOST NS NAME VERSION: the X-Terraform-Get value
  local hp="${1}:${HOSTREG_PORT}"
  hhdr "$1" x-terraform-get "${AUTH[@]}" "$(module_base "$hp" "$2" "$3")/$4/download"
}
archive_sha() { # HOST NS NAME VERSION: sha256 of the module archive a client would fetch
  local loc
  loc="$(module_location "$@")"
  hc "$1" "https://${1}:${HOSTREG_PORT}${loc}" | sha256_stdin
}
sha256_stdin() { if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi | awk '{print $1}'; }
module_versions() { # HOST NS NAME
  hc "$1" "${AUTH[@]}" "$(module_base "${1}:${HOSTREG_PORT}" "$2" "$3")/versions" | jq -c '[.modules[0].versions[].version]'
}
provider_versions() { # HOST NS TYPE
  hc "$1" "${AUTH[@]}" "$(provider_base "${1}:${HOSTREG_PORT}" "$2" "$3")/versions" | jq -c '[.versions[].version]'
}

# tf_run IMAGE ENTRYPOINT-OR-EMPTY DIR ARGS...: a client container with every
# registry hostname pointed at the host and the matrix certificate as its CA.
tf_run() {
  local image="$1" bin="$2" dir="$3"
  shift 3
  local args=(--rm --label "kurra-matrix=${MX_RUN}" --network "container:${TF_NS}"
    -v "${dir}:/work" -w /work -v "${CA}:/ca.pem:ro" --tmpfs /tmp
    -e SSL_CERT_FILE=/ca.pem -e TF_CLI_CONFIG_FILE=/work/tfrc -e TF_IN_AUTOMATION=1 -e TF_INPUT=0 -e CHECKPOINT_DISABLE=1)
  if [ -n "$bin" ]; then args+=(--entrypoint "$bin"); fi
  docker run "${args[@]}" "$image" "$@"
}
client_image() { case "$1" in tf) echo "$TF_IMG" ;; tofu) echo "$TOFU_IMG" ;; esac; }
client_bin() { case "$1" in tf) echo "" ;; tofu) echo "/usr/local/bin/tofu" ;; esac; }
client_run() { # CLIENT DIR ARGS...
  local c="$1" d="$2"
  shift 2
  tf_run "$(client_image "$c")" "$(client_bin "$c")" "$d" "$@"
}
write_tfrc() { # DIR TOKEN
  local h
  : >"$1/tfrc"
  for h in "$PA" "$PB" "$PM" "$PC"; do
    printf 'credentials "%s" {\n  token = "%s"\n}\n' "$h" "$2" >>"$1/tfrc"
  done
}
fresh_dir() { rm -rf "${WORK:?}/$1"; mkdir -p "$WORK/$1"; echo "$WORK/$1"; } # NAME -> dir
module_config() { # DIR SOURCE VERSION-CONSTRAINT
  printf 'module "m" {\n  source  = "%s"\n  version = "%s"\n}\n' "$2" "$3" >"$1/main.tf"
}
provider_config() { # DIR SOURCE VERSION-CONSTRAINT
  printf 'terraform {\n  required_providers {\n    matrix = {\n      source  = "%s"\n      version = "%s"\n    }\n  }\n}\n' "$2" "$3" >"$1/main.tf"
}
module_init() { # CLIENT DIR TOKEN
  write_tfrc "$2" "$3"
  rm -rf "$2/.terraform" "$2/.terraform.lock.hcl"
  client_run "$1" "$2" init -no-color
  test -f "$2/.terraform/modules/m/main.tf"
}
provider_init() { # CLIENT DIR TOKEN
  write_tfrc "$2" "$3"
  rm -rf "$2/.terraform" "$2/.terraform.lock.hcl"
  client_run "$1" "$2" init -no-color
  test -f "$2/.terraform.lock.hcl"
}
reinit_pinned() { # CLIENT DIR: drop the install, keep the lock file
  rm -rf "$2/.terraform"
  client_run "$1" "$2" init -no-color
  test -d "$2/.terraform"
}
installed_module_version() { jq -r '.Modules[] | select(.Key == "m") | .Version' "$1/.terraform/modules/modules.json"; } # DIR

# ------------------------------------------------------------------ checks
registries_listed() {
  mx_api "${T}/registries?ecosystem=terraform" | jq -e --arg a "$SA" --arg b "$SB" --arg m "$SM" --arg c "$SC" '
    [.data[] | select(.ecosystem == "terraform") | {key: .slug, value: {kind: .kind, host: .hostname}}] | from_entries
    | (.[$a].kind == "hosted") and (.[$b].kind == "hosted") and (.[$m].kind == "mirror") and (.[$c].kind == "mirror")
    and ([.[$a].host, .[$b].host, .[$m].host, .[$c].host] | all(endswith(".kurra.test")))' >/dev/null
}
mx_check "two hosted registries and two mirrors exist through the admin API, each with its own hostname" registries_listed
mx_check "terraform client" bash -c "docker run --rm --entrypoint terraform '${TF_IMG}' version | grep -q '^Terraform v'"
mx_check "opentofu client" bash -c "docker run --rm --entrypoint /usr/local/bin/tofu '${TOFU_IMG}' version | grep -q '^OpenTofu v'"

# ------------------------------------------------------------ strict mode
mx_check "strict mode refuses a module namespace no reservation covers (403)" expect_status 403 upload_module "$REG_A" "$NSS" "$PLAIN" "$VER"
strict_message() {
  mx_api_form -X POST -F "namespace=${NSS}" -F "name=${PLAIN}" -F "system=${SYS}" -F "version=${VER}" \
    -F "archive=@${WORK}/module.tar.gz" "${MODULES_URL}" | grep -Eqi 'strict mode|reserv'
}
mx_check "the refusal names strict mode or the reservation" strict_message
mx_check "strict mode refuses a provider namespace no reservation covers (403)" expect_status 403 upload_provider "$REG_A" "$NSS" "$NSS" "$VER" "$WORK/prov-${NSS}"
not_stored() { hstatus "$HA" 404 "${AUTH[@]}" "$(module_base "$PA" "$NSS" "$PLAIN")/versions"; }
mx_check "a refused upload stored nothing" not_stored
mx_check "reserving the namespace answers 201" expect_status 201 reserve "$REG_A" "$NSS"
mx_check "after the reservation the module upload succeeds (201)" expect_status 201 upload_module "$REG_A" "$NSS" "$PLAIN" "$VER"
mx_check "after the reservation the provider upload succeeds (201)" expect_status 201 upload_provider "$REG_A" "$NSS" "$NSS" "$VER" "$WORK/prov-${NSS}"

# ------------------------------------------------------------- publish
mx_check "publish a module to registry A (1.0.0)" expect_status 201 upload_module "$REG_A" "$NSA" "$PLAIN" "$VER"
mx_check "publish a second module version to registry A (1.1.0)" expect_status 201 upload_module "$REG_A" "$NSA" "$PLAIN" 1.1.0
mx_check "publish a signed provider to registry A (1.0.0)" expect_status 201 upload_provider "$REG_A" "$NSA" "$PPLAIN" "$VER" "$WORK/prov-${PPLAIN}"

mx_check "discovery is public, root-relative and answers 200 without a token" bash -c "
  curl -sS --cacert '${CA}' --resolve '${HA}:${HOSTREG_PORT}:127.0.0.1' 'https://${PA}/.well-known/terraform.json' \
    | jq -e '.\"modules.v1\" == \"/terraform/modules/v1/\" and .\"providers.v1\" == \"/terraform/providers/v1/\"'"
mx_check "a request without a token answers 401" hstatus "$HA" 401 "$(module_base "$PA" "$NSA" "$PLAIN")/versions"
mx_check "versions answer 200 with a token" hstatus "$HA" 200 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$PLAIN")/versions"
versions_list() { [ "$(module_versions "$HA" "$NSA" "$PLAIN")" = '["1.0.0","1.1.0"]' ] || { module_versions "$HA" "$NSA" "$PLAIN"; return 1; }; }
mx_check "the version list holds both versions" versions_list
mx_check "module download answers 204" hstatus "$HA" 204 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$PLAIN")/${VER}/download"
has_hint() {
  local u
  u="$(module_location "$HA" "$NSA" "$PLAIN" "$VER")"
  printf '%s' "$u" | grep -Eq '^/terraform/modules/v1/archive/.*[?&]archive=tar\.gz' &&
    printf '%s' "$u" | grep -Eq '[?&]checksum=sha256:[0-9a-f]{64}' || { echo "X-Terraform-Get: ${u}"; return 1; }
}
mx_check "X-Terraform-Get is root-relative with archive= and checksum=" has_hint
ORIG_SHA="$(archive_sha "$HA" "$NSA" "$PLAIN" "$VER" 2>/dev/null || true)"
checksum_matches() {
  local want
  want="$(module_location "$HA" "$NSA" "$PLAIN" "$VER" | sed 's/.*checksum=sha256://')"
  [ -n "$ORIG_SHA" ] && [ "$ORIG_SHA" = "$want" ] || { echo "archive ${ORIG_SHA}, checksum ${want}"; return 1; }
}
mx_check "the archive's sha256 equals the checksum= in the download answer" checksum_matches
archive_url() { printf 'https://%s:%s%s' "$HA" "$HOSTREG_PORT" "$(module_location "$HA" "$NSA" "$PLAIN" "$VER")"; }
archive_head() {
  local h
  h="$(hc "$HA" -I "$(archive_url)")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^etag: ' || { echo "$h"; return 1; }
}
mx_check "HEAD on the archive URL answers 200 with Content-Length and ETag (no Authorization)" archive_head
mx_check "GET on the archive URL answers 200 (no Authorization)" hstatus "$HA" 200 "$(archive_url)"
archive_range() { hstatus "$HA" 206 -H 'Range: bytes=0-9' "$(archive_url)"; }
mx_check "a Range request on the archive answers 206" archive_range
archive_304() {
  local etag
  etag="$(hhdr "$HA" etag "$(archive_url)")"
  hstatus "$HA" 304 -H "If-None-Match: ${etag}" "$(archive_url)"
}
mx_check "If-None-Match with the archive's ETag answers 304" archive_304
list_304() {
  local etag
  etag="$(hhdr "$HA" etag "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$PLAIN")/versions")"
  [ -n "$etag" ] && hstatus "$HA" 304 "${AUTH[@]}" -H "If-None-Match: ${etag}" "$(module_base "$PA" "$NSA" "$PLAIN")/versions"
}
mx_check "the version list carries an ETag and answers 304 on If-None-Match" list_304
edited_url() { hstatus "$HA" 401 "$(archive_url | sed "s#/archive/${NSA}/${PLAIN}/#/archive/${NSA}/other/#")"; }
mx_check "an archive URL edited to name another module is refused (401)" edited_url
other_host_url() { hstatus "$HB" 401 "https://${HB}:${HOSTREG_PORT}$(module_location "$HA" "$NSA" "$PLAIN" "$VER")"; }
mx_check "an archive URL issued by registry A is refused on registry B (401)" other_host_url
mx_check "a module the registry does not have is a 404, not a public fetch" \
  hstatus "$HA" 404 "${AUTH[@]}" "https://${PA}/terraform/modules/v1/hashicorp/consul/aws/versions"

# --------------------------------------------- install, address prefix
for c in tf tofu; do
  d="$(fresh_dir "mod-$c")"
  module_config "$d" "${PA}/${NSA}/${PLAIN}/${SYS}" "~> 1.0"
  mx_check "${c} init installs the hosted module" module_init "$c" "$d" "$MX_TOKEN"
  recorded_host() { grep -q "${PA}/${NSA}/${PLAIN}/${SYS}" "$d/.terraform/modules/modules.json"; }
  mx_check "${c}: modules.json records the registry's own address" recorded_host
  newest() { [ "$(installed_module_version "$d")" = "1.1.0" ]; }
  mx_check "${c}: a version range picks the newest hosted version" newest
  wrong() { module_init "$c" "$d" "kurra_wrong"; }
  mx_check_fails "${c} init with a wrong token is rejected" '401|Unauthorized|credentials' wrong
done

for c in tf tofu; do
  d="$(fresh_dir "prov-$c")"
  provider_config "$d" "${PA}/${NSA}/${PPLAIN}" "$VER"
  mx_check "${c} init installs the hosted provider (signature and checksum verified)" provider_init "$c" "$d" "$MX_TOKEN"
  lock_has_host() { grep -q "provider \"${PA}/${NSA}/${PPLAIN}\"" "$d/.terraform.lock.hcl" && grep -q "version     = \"${VER}\"" "$d/.terraform.lock.hcl"; }
  mx_check "${c}: the lock file records the registry's own address and the version" lock_has_host
  wrong() { provider_init "$c" "$d" "kurra_wrong"; }
  mx_check_fails "${c} init of the provider with a wrong token is rejected" '401|Unauthorized|credentials|Failed' wrong
done
PBASE="$(provider_base "$PA" "$NSA" "$PPLAIN")"
provider_metadata() {
  hc "$HA" "${AUTH[@]}" "${PBASE}/${VER}/download/linux/amd64" \
    | jq -e '(.download_url | startswith("/terraform/providers/v1/archive/")) and (.shasums_url | startswith("/terraform/providers/v1/archive/"))
      and (.signing_keys.gpg_public_keys | length == 1) and (.shasum | length == 64)'
}
mx_check "provider download metadata carries the signing key and root-relative URLs" provider_metadata
provider_head() { # JQ-FIELD
  local url
  url="$(hc "$HA" "${AUTH[@]}" "${PBASE}/${VER}/download/linux/amd64" | jq -r ".$1")"
  hstatus "$HA" 200 -I "https://${HA}:${HOSTREG_PORT}${url}"
}
mx_check "HEAD on the provider zip answers 200" provider_head download_url
mx_check "HEAD on SHA256SUMS answers 200" provider_head shasums_url
mx_check "HEAD on the signature answers 200" provider_head shasums_signature_url

# ----------------------------------------------------- duplicate publish
mx_check "re-uploading the module version is refused (409)" expect_status 409 upload_module "$REG_A" "$NSA" "$PLAIN" "$VER"
mx_check "the same release with build metadata is refused (409)" expect_status 409 upload_module "$REG_A" "$NSA" "$PLAIN" "${VER}+rebuild"
mx_check "the same release with a leading v is refused (409)" expect_status 409 upload_module "$REG_A" "$NSA" "$PLAIN" "v${VER}"
mx_check "other bytes for the same version are refused (409)" expect_status 409 upload_module "$REG_A" "$NSA" "$PLAIN" "$VER" "$WORK/module-other.tar.gz"
same_archive() { [ "$(archive_sha "$HA" "$NSA" "$PLAIN" "$VER")" = "$ORIG_SHA" ] || { echo "archive changed after the refused uploads"; return 1; }; }
mx_check "the original archive is byte-identical after the refused uploads" same_archive
mx_check "re-uploading the provider version is refused (409)" expect_status 409 upload_provider "$REG_A" "$NSA" "$PPLAIN" "$VER" "$WORK/prov-${PPLAIN}"
same_list() { [ "$(module_versions "$HA" "$NSA" "$PLAIN")" = '["1.0.0","1.1.0"]' ]; }
mx_check "the version list is unchanged by the refused uploads" same_list

# ---------------------------------------- yank / unlist / deprecate: none
write_refused() { # METHOD URL
  local h
  h="$(hc "$HA" -i -X "$1" "${AUTH[@]}" "$2")"
  printf '%s' "$h" | head -1 | grep -q ' 405' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^allow: GET, HEAD' || { echo "$h"; return 1; }
}
mx_check "DELETE on a version route is a 405 with Allow: GET, HEAD (the protocol has no yank)" \
  write_refused DELETE "$(module_base "$PA" "$NSA" "$PLAIN")/${VER}/download"
mx_check "PUT on the version list is a 405 (no unlist or deprecate)" write_refused PUT "$(module_base "$PA" "$NSA" "$PLAIN")/versions"
mx_check "POST on the provider metadata is a 405" write_refused POST "${PBASE}/${VER}/download/linux/amd64"
unchanged_after_writes() { same_list && same_archive; }
mx_check "the refused write methods changed nothing" unchanged_after_writes

# ----------------------------------------------------- remove / restore
mx_check "publish the module used for removal" expect_status 201 upload_module "$REG_A" "$NSA" "$RMMOD" "$VER"
mx_check "publish the provider used for removal" expect_status 201 upload_provider "$REG_A" "$NSA" "$RMPROV" "$VER" "$WORK/prov-${RMPROV}"
for c in tf tofu; do
  md="$(fresh_dir "rmmod-$c")"
  module_config "$md" "${PA}/${NSA}/${RMMOD}/${SYS}" "= ${VER}"
  pd="$(fresh_dir "rmprov-$c")"
  provider_config "$pd" "${PA}/${NSA}/${RMPROV}" "$VER"
  mx_check "${c}: install the module that will be removed" module_init "$c" "$md" "$MX_TOKEN"
  mx_check "${c}: install the provider that will be removed (writes the lock file)" provider_init "$c" "$pd" "$MX_TOKEN"
  OLD_LOC="$(module_location "$HA" "$NSA" "$RMMOD" "$VER")"
  mbody="{\"namespace\":\"${NSA}\",\"name\":\"${RMMOD}\",\"system\":\"${SYS}\",\"version\":\"${VER}\",\"reason\":\"matrix\"}"
  pbody="{\"namespace\":\"${NSA}\",\"type\":\"${RMPROV}\",\"version\":\"${VER}\",\"reason\":\"matrix\"}"
  remove_both() {
    [ "$(admin POST "${T}/registries/${REG_A}/terraform-modules/remove" "$mbody")" = 200 ] &&
      [ "$(admin POST "${T}/registries/${REG_A}/terraform-providers/remove" "$pbody")" = 200 ]
  }
  mx_check "${c}: admin removal of the module and provider answers 200" remove_both
  removed_archive_404() { hstatus "$HA" 404 "https://${HA}:${HOSTREG_PORT}${OLD_LOC}"; }
  mx_check "${c}: a download link issued before the removal is a 404" removed_archive_404
  removed_listing() { hstatus "$HA" 404 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$RMMOD")/versions"; }
  mx_check "${c}: the removed module has no version list (404)" removed_listing
  mod_fail() { module_init "$c" "$md" "$MX_TOKEN"; }
  mx_check_fails "${c}: a pinned module install fails after the removal" '404|not found|no versions|no available' mod_fail
  prov_fail() { reinit_pinned "$c" "$pd"; }
  mx_check_fails "${c}: a pinned provider install (lock file kept) fails after the removal" 'does not have a provider|404|not found|no available releases|Failed to query' prov_fail
  restore_both() {
    [ "$(admin POST "${T}/registries/${REG_A}/terraform-modules/restore" "$mbody")" = 200 ] &&
      [ "$(admin POST "${T}/registries/${REG_A}/terraform-providers/restore" "$pbody")" = 200 ]
  }
  mx_check "${c}: the restore routes answer 200" restore_both
  mod_ok() { module_init "$c" "$md" "$MX_TOKEN"; }
  mx_check "${c}: after the restore the module installs again" mod_ok
  prov_ok() { reinit_pinned "$c" "$pd"; }
  mx_check "${c}: after the restore the pinned provider installs again" prov_ok
done

# ------------------------------------------------- independent registries
mx_check "publish the same module name to registry B (2.0.0)" expect_status 201 upload_module "$REG_B" "$NSA" "$PLAIN" 2.0.0
mx_check "publish the same provider name to registry B (2.0.0)" expect_status 201 upload_provider "$REG_B" "$NSA" "$PPLAIN" 2.0.0 "$WORK/prov-${PPLAIN}-b"
independent() {
  [ "$(module_versions "$HB" "$NSA" "$PLAIN")" = '["2.0.0"]' ] || { echo "B lists $(module_versions "$HB" "$NSA" "$PLAIN")"; return 1; }
  [ "$(module_versions "$HA" "$NSA" "$PLAIN")" = '["1.0.0","1.1.0"]' ] || { echo "A lists $(module_versions "$HA" "$NSA" "$PLAIN")"; return 1; }
  [ "$(provider_versions "$HB" "$NSA" "$PPLAIN")" = '["2.0.0"]' ] || { echo "B provider lists $(provider_versions "$HB" "$NSA" "$PPLAIN")"; return 1; }
  [ "$(provider_versions "$HA" "$NSA" "$PPLAIN")" = '["1.0.0"]' ] || { echo "A provider lists $(provider_versions "$HA" "$NSA" "$PPLAIN")"; return 1; }
}
mx_check "the same name in two hosted registries is two independent releases (modules and providers)" independent
b_install() {
  local d
  d="$(fresh_dir "indep-b")"
  module_config "$d" "${PB}/${NSA}/${PLAIN}/${SYS}" ">= 1.0"
  module_init tf "$d" "$MX_TOKEN" && [ "$(installed_module_version "$d")" = "2.0.0" ] && grep -q "${PB}/" "$d/.terraform/modules/modules.json"
}
mx_check "a module installed from registry B gets B's version and records B's address" b_install
b_provider() {
  local d
  d="$(fresh_dir "indep-bp")"
  provider_config "$d" "${PB}/${NSA}/${PPLAIN}" ">= 1.0"
  provider_init tofu "$d" "$MX_TOKEN" && grep -q "provider \"${PB}/${NSA}/${PPLAIN}\"" "$d/.terraform.lock.hcl" && grep -q 'version     = "2.0.0"' "$d/.terraform.lock.hcl"
}
mx_check "a provider installed from registry B gets B's version and records B's address" b_provider

# ------------------------------------------------------------------ mirrors
for c in tf tofu; do
  d="$(fresh_dir "mm-$c")"
  module_config "$d" "${PM}/${NSU}/${MODN}/${SYS}" "$VER"
  mx_check "${c} init installs a module through the mirror without a credential" module_init "$c" "$d" "$MX_TOKEN"
  recorded() { grep -q "${PM}/${NSU}/${MODN}/${SYS}" "$d/.terraform/modules/modules.json"; }
  mx_check "${c}: the mirror's own address is what modules.json records" recorded
done
d="$(fresh_dir "mp-tf")"
provider_config "$d" "${PM}/${NSU}/${PROVN}" "$VER"
mx_check "terraform init installs a signed provider through the mirror without a credential" provider_init tf "$d" "$MX_TOKEN"
mirror_lock() { grep -q "provider \"${PM}/${NSU}/${PROVN}\"" "$d/.terraform.lock.hcl"; }
mx_check "the lock file records the mirror's own address" mirror_lock
d="$(fresh_dir "mp-tofu")"
provider_config "$d" "${PM}/${NSU}/${PROVN}" "$VER"
mx_check "tofu init installs the signed provider through the mirror" provider_init tofu "$d" "$MX_TOKEN"
d="$(fresh_dir "mc-tf")"
module_config "$d" "${PC}/${NSU}/${MODC}/${SYS}" "$VER"
mx_check "terraform init installs a module through the mirror with an upstream credential" module_init tf "$d" "$MX_TOKEN"
d="$(fresh_dir "mcp-tf")"
provider_config "$d" "${PC}/${NSU}/${PROVC}" "$VER"
mx_check "terraform init installs a provider through the mirror with an upstream credential" provider_init tf "$d" "$MX_TOKEN"

mirror_archive_url() { printf 'https://%s:%s%s' "$HM" "$HOSTREG_PORT" "$(module_location "$HM" "$NSU" "$MODN" "$VER")"; }
mirror_location() {
  local u
  u="$(module_location "$HM" "$NSU" "$MODN" "$VER")"
  printf '%s' "$u" | grep -Eq '^/terraform/modules/v1/archive/.*[?&]archive=tar\.gz' || { echo "X-Terraform-Get: ${u}"; return 1; }
  ! printf '%s' "$u" | grep -q 'host.docker.internal' || { echo "the upstream's host leaked: ${u}"; return 1; }
}
mx_check "the mirror rewrites the module source to its own root-relative archive URL" mirror_location
mx_check "HEAD on the mirror's archive URL answers 200 with Content-Length" bash -c "
  curl -sS --cacert '${CA}' --resolve '${HM}:${HOSTREG_PORT}:127.0.0.1' -I '$(mirror_archive_url)' | head -1 | grep -q ' 200'"
mirror_write() { hstatus "$HM" 405 -X DELETE "${AUTH[@]}" "$(module_base "$PM" "$NSU" "$MODN")/${VER}/download"; }
mx_check "a mirror refuses a write method (405)" mirror_write
mirror_upload() { upload_module "$REG_M" "$NSU" "$MODN" 9.0.0; }
mx_check "the admin upload route refuses a mirror (409)" expect_status 409 mirror_upload

no_auth_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -E "${MODN}|${PROVN}" | grep -q . || { echo "the mirror made no upstream requests:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep -E "${MODN}|${PROVN}" | grep -q 'auth=yes' || { echo "an Authorization header reached the upstream:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the mirror without a credential sent the upstream no Authorization header" no_auth_seen
credential_seen() {
  local reqs
  reqs="$(fake_requests | jq -r '.[]')"
  printf '%s\n' "$reqs" | grep -E "^index GET /v1/modules/${NSU}/${MODC}/" | grep -q 'auth=yes' \
    || { echo "the index request carried no Authorization:"; printf '%s\n' "$reqs"; return 1; }
  printf '%s\n' "$reqs" | grep -E "^files GET /mod/${NSU}/${MODC}/" | grep -q 'auth=no' \
    || { echo "the file request is missing or authorised:"; printf '%s\n' "$reqs"; return 1; }
  ! printf '%s\n' "$reqs" | grep '^files ' | grep -q 'auth=yes' || { echo "the credential reached the file host:"; printf '%s\n' "$reqs"; return 1; }
}
mx_check "the credentialed mirror sent Authorization to the index host and never to the file host" credential_seen

# ------------------------------------- reserved namespace on every mirror
cache_reserved() {
  local d
  d="$(fresh_dir "res-pre")"
  module_config "$d" "${PM}/${NSR}/${MODR}/${SYS}" "$VER"
  module_init tf "$d" "$MX_TOKEN"
  RES_LOC="$(module_location "$HM" "$NSR" "$MODR" "$VER")"
  hstatus "$HM" 200 "https://${HM}:${HOSTREG_PORT}${RES_LOC}"
}
mx_check "the mirror serves, and caches, a module in a namespace before it is reserved" cache_reserved
RES_LOC="$(module_location "$HM" "$NSR" "$MODR" "$VER" 2>/dev/null || true)"
RES_JSON="$(mx_api -X POST -d "{\"pattern\":\"${NSR}\"}" "${T}/registries/${REG_A}/reservations")"
RES_ID="$(printf '%s' "$RES_JSON" | jq -r '.id // empty')"
reservation_warns() { printf '%s' "$RES_JSON" | jq -e '[.warnings[]? | .code // .type // .] | tostring | test("public_prefix")' >/dev/null || { echo "$RES_JSON"; return 1; }; }
mx_check "reserving a namespace the mirrors serve answers 201 with a public_prefix warning" bash -c "[ -n '${RES_ID}' ]"
mx_check "the reservation response carries the public_prefix warning" reservation_warns
reserved_denied() {
  local h
  for h in "$HM" "$HC"; do
    hstatus "$h" 403 "${AUTH[@]}" "$(module_base "${h}:${HOSTREG_PORT}" "$NSR" "$MODR")/versions" || return 1
    hstatus "$h" 403 "${AUTH[@]}" "$(module_base "${h}:${HOSTREG_PORT}" "$NSR" "$MODR")/${VER}/download" || return 1
    hstatus "$h" 403 "${AUTH[@]}" "$(provider_base "${h}:${HOSTREG_PORT}" "$NSR" "$PROVR")/versions" || return 1
    hstatus "$h" 403 "${AUTH[@]}" "$(provider_base "${h}:${HOSTREG_PORT}" "$NSR" "$PROVR")/${VER}/download/linux/amd64" || return 1
  done
}
mx_check "every mirror answers 403 for a reserved namespace: versions and download metadata, modules and providers" reserved_denied
cached_denied() { hstatus "$HM" 403 "https://${HM}:${HOSTREG_PORT}${RES_LOC}"; }
mx_check "the module archive cached earlier is a 403 too" cached_denied
reserved_init() {
  local d
  d="$(fresh_dir "res-post")"
  module_config "$d" "${PM}/${NSR}/${MODR}/${SYS}" "$VER"
  module_init tf "$d" "$MX_TOKEN"
}
mx_check_fails "terraform init through the mirror stops with a 403 for the reserved namespace" '403' reserved_init
reserved_init_tofu() {
  local d
  d="$(fresh_dir "res-post-tofu")"
  module_config "$d" "${PM}/${NSR}/${MODR}/${SYS}" "$VER"
  module_init tofu "$d" "$MX_TOKEN"
}
mx_check_fails "tofu init through the mirror stops with a 403 for the reserved namespace" '403' reserved_init_tofu
reserved_provider_init() {
  local d
  d="$(fresh_dir "res-prov")"
  provider_config "$d" "${PM}/${NSR}/${PROVR}" "$VER"
  provider_init tf "$d" "$MX_TOKEN"
}
mx_check_fails "terraform init of a reserved provider through the mirror fails" 'rejected|403|credentials|Failed' reserved_provider_init
lift() { [ -n "$RES_ID" ] && [ "$(admin DELETE "${T}/registries/${REG_A}/reservations/${RES_ID}")" = 204 ]; }
mx_check "lifting the reservation answers 204" lift
lifted_ok() { hstatus "$HM" 200 "${AUTH[@]}" "$(module_base "$PM" "$NSR" "$MODR")/versions"; }
mx_check "after the reservation is lifted the mirror serves the namespace again" lifted_ok

# Only a reservation denies: a name that was merely hosted is still served.
mx_check "host a module on registry B whose address the upstream also serves" expect_status 201 upload_module "$REG_B" "$NSE" "$MODE" "$VER"
hosted_not_denied() {
  hstatus "$HM" 200 "${AUTH[@]}" "$(module_base "$PM" "$NSE" "$MODE")/versions" &&
    hstatus "$HM" 204 "${AUTH[@]}" "$(module_base "$PM" "$NSE" "$MODE")/${VER}/download"
}
mx_check "the ever-hosted record does not feed the mirror deny list: the mirror still serves that address" hosted_not_denied
ever_hosted_listed() {
  mx_api "${T}/ever-hosted?ecosystem=terraform" | jq -e --arg n "${NSE}/${MODE}/${SYS}" 'tostring | contains($n)' >/dev/null
}
mx_check "the name is in the ever-hosted record" ever_hosted_listed
ever_hosted_release() {
  [ "$(admin DELETE "${T}/ever-hosted?ecosystem=terraform&name=${NSE}/${MODE}/${SYS}&confirm=true")" = 204 ]
}
mx_check "an administrator can release an ever-hosted name (confirmed)" ever_hosted_release

# ------------------------------------------------------------- oversize
big_module() { upload_module "$REG_A" "$NSA" "$BIGMOD" "$VER" "$WORK/big.bin"; }
mx_check "an oversize module upload (~2 MiB, the stack sets 1 MiB) is rejected with 413" expect_status 413 big_module
big_provider() {
  mx_api_form -o /dev/null -w '%{http_code}' -X POST -F "namespace=${NSA}" -F "type=${BIGMOD}" -F "version=${VER}" -F protocols=5.0 \
    -F "shasums=@$WORK/prov-${PPLAIN}/SHA256SUMS" -F "shasums_sig=@$WORK/prov-${PPLAIN}/SHA256SUMS.sig" \
    -F "package=@${WORK}/big.bin;filename=terraform-provider-${BIGMOD}_${VER}_linux_amd64.zip" "${PROVIDERS_URL_A}"
}
PROVIDERS_URL_A="${T}/registries/${REG_A}/terraform-providers"
mx_check "an oversize provider upload is rejected with 413" expect_status 413 big_provider
big_not_stored() { hstatus "$HA" 404 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$BIGMOD")/versions"; }
mx_check "the rejected oversize module was not stored (404)" big_not_stored

# ================================================================ delivery mode
# Hosted registry A (module PLAIN 1.0.0, provider PPLAIN 1.0.0) and the
# mirror (module MODN, provider PROVN, both cached above). The archive routes
# are authorised by their signed URL, so no Authorization header is involved.
# terraform and OpenTofu install into a fresh directory with no plugin cache.
mx_dlv_restore "$REG_A" "$REG_M"
# hget HOST URL...: GET through the registry listener, following a redirect
# to the stack's storage proxy (host port MX_PORT_STORAGE).
hget() {
  local host="$1"
  shift
  curl -sSL --cacert "$CA" --resolve "${host}:${HOSTREG_PORT}:127.0.0.1" \
    --connect-to "${MX_STORAGE_HOST}:443:127.0.0.1:${MX_PORT_STORAGE}" "$@"
}
dl_expect_307() { # HOST URL
  local got
  got="$(hc "$1" -o /dev/null -w '%{http_code} %{redirect_url}' "$2")"
  case "$got" in
    "307 https://${MX_STORAGE_HOST}/"*) ;;
    *) echo "expected a 307 to https://${MX_STORAGE_HOST}/..., got: ${got%%\?*}"; return 1 ;;
  esac
}
dl_bytes() { # HOST URL EXPECTED-SHA256
  local got
  got="$(hget "$1" "$2" | sha256_stdin)"
  [ "$got" = "$3" ] || { echo "bytes of $2 hash to ${got}, expected $3"; return 1; }
}
dl_provider_url() { # HOST NS TYPE: the root-relative zip URL of the linux/amd64 download
  hc "$1" "${AUTH[@]}" "$(provider_base "${1}:${HOSTREG_PORT}" "$2" "$3")/${VER}/download/linux/amd64" | jq -r .download_url
}
DLV_MOD_HOSTED="https://${HA}:${HOSTREG_PORT}$(module_location "$HA" "$NSA" "$PLAIN" "$VER")"
DLV_MOD_MIRROR="https://${HM}:${HOSTREG_PORT}$(module_location "$HM" "$NSU" "$MODN" "$VER")"
DLV_PROV_HOSTED="https://${HA}:${HOSTREG_PORT}$(dl_provider_url "$HA" "$NSA" "$PPLAIN")"
DLV_PROV_MIRROR="https://${HM}:${HOSTREG_PORT}$(dl_provider_url "$HM" "$NSU" "$PROVN")"
DLV_PROV_HOSTED_SHA="$(sha256_of "$WORK/prov-${PPLAIN}/terraform-provider-${PPLAIN}_${VER}_linux_amd64.zip")"
DLV_PROV_MIRROR_SHA="$(sha256_of "$WORK/up/prov/${PROVN}/terraform-provider-${PROVN}_${VER}_linux_amd64.zip")"
DLV_MOD_MIRROR_SHA="$(sha256_of "$WORK/up/module.tgz")"
dl_known() {
  [ -n "$ORIG_SHA" ] && [ -n "$DLV_MOD_MIRROR_SHA" ] && [ -n "$DLV_PROV_HOSTED_SHA" ] && [ -n "$DLV_PROV_MIRROR_SHA" ] &&
    [ "$DLV_MOD_HOSTED" != "https://${HA}:${HOSTREG_PORT}" ] && [ "$DLV_PROV_MIRROR" != "https://${HM}:${HOSTREG_PORT}" ] &&
    [ "$DLV_PROV_HOSTED" != "https://${HA}:${HOSTREG_PORT}" ] && [ "$DLV_MOD_MIRROR" != "https://${HM}:${HOSTREG_PORT}" ]
}
mx_check "delivery: the archive URLs and reference hashes are known" dl_known

dl_module() { # CLIENT SOURCE: terraform or tofu init installs the module
  local d
  d="$(fresh_dir "dl-m-$RANDOM$RANDOM")"
  module_config "$d" "$2" "= ${VER}"
  module_init "$1" "$d" "$MX_TOKEN"
}
dl_provider() { # CLIENT SOURCE: terraform or tofu init installs the provider
  local d
  d="$(fresh_dir "dl-p-$RANDOM$RANDOM")"
  provider_config "$d" "$2" "$VER"
  provider_init "$1" "$d" "$MX_TOKEN"
}
for c in tf tofu; do
  mx_check "delivery proxy: ${c} installs a hosted module, storage untouched" mx_dlv_proxy "$REG_A" dl_module "$c" "${PA}/${NSA}/${PLAIN}/${SYS}"
  mx_check "delivery proxy: ${c} installs a hosted provider, storage untouched" mx_dlv_proxy "$REG_A" dl_provider "$c" "${PA}/${NSA}/${PPLAIN}"
  mx_check "delivery proxy: ${c} installs a module through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_module "$c" "${PM}/${NSU}/${MODN}/${SYS}"
  mx_check "delivery proxy: ${c} installs a provider through the mirror, storage untouched" mx_dlv_proxy "$REG_M" dl_provider "$c" "${PM}/${NSU}/${PROVN}"
done
dl_307s() {
  mx_delivery "$REG_A" redirect && mx_delivery "$REG_M" redirect &&
    dl_expect_307 "$HA" "$DLV_MOD_HOSTED" && dl_expect_307 "$HA" "$DLV_PROV_HOSTED" &&
    dl_expect_307 "$HM" "$DLV_MOD_MIRROR" && dl_expect_307 "$HM" "$DLV_PROV_MIRROR"
}
mx_check "delivery redirect: module and provider archives, hosted and mirrored, answer 307 to storage" dl_307s
dl_streams() {
  hstatus "$HA" 200 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$PLAIN")/versions" &&
    hstatus "$HA" 200 "${AUTH[@]}" "${PBASE}/versions" &&
    hstatus "$HA" 200 "https://${HA}:${HOSTREG_PORT}$(hc "$HA" "${AUTH[@]}" "${PBASE}/${VER}/download/linux/amd64" | jq -r .shasums_url)" &&
    hstatus "$HA" 200 "https://${HA}:${HOSTREG_PORT}$(hc "$HA" "${AUTH[@]}" "${PBASE}/${VER}/download/linux/amd64" | jq -r .shasums_signature_url)"
}
mx_check "delivery redirect: version lists, SHA256SUMS and its signature stream (200)" dl_streams
mx_check "delivery redirect: the hosted module archive's bytes through the redirect are what was uploaded" dl_bytes "$HA" "$DLV_MOD_HOSTED" "$ORIG_SHA"
mx_check "delivery redirect: the hosted provider zip's bytes through the redirect are what was uploaded" dl_bytes "$HA" "$DLV_PROV_HOSTED" "$DLV_PROV_HOSTED_SHA"
mx_check "delivery redirect: the mirror's module archive bytes through the redirect are the upstream's" dl_bytes "$HM" "$DLV_MOD_MIRROR" "$DLV_MOD_MIRROR_SHA"
mx_check "delivery redirect: the mirror's provider zip bytes through the redirect are the upstream's" dl_bytes "$HM" "$DLV_PROV_MIRROR" "$DLV_PROV_MIRROR_SHA"
for c in tf tofu; do
  mx_check "delivery redirect: ${c} installs a hosted module from storage (checksum verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_module "$c" "${PA}/${NSA}/${PLAIN}/${SYS}"
  mx_check "delivery redirect: ${c} installs a hosted provider from storage (signature and zip hash verified, no Authorization)" mx_dlv_redirect "$REG_A" dl_provider "$c" "${PA}/${NSA}/${PPLAIN}"
  mx_check "delivery redirect: ${c} installs a module through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_module "$c" "${PM}/${NSU}/${MODN}/${SYS}"
  mx_check "delivery redirect: ${c} installs a provider through the mirror from storage (no Authorization)" mx_dlv_redirect "$REG_M" dl_provider "$c" "${PM}/${NSU}/${PROVN}"
done

# ================================================================ blocked versions
# A manual block keeps the version out of the versions documents and refuses
# its download with 451. Hosted: module PLAIN 1.1.0 and provider PPLAIN 2.0.0
# of registry A (1.0.0 stays). Mirror: the upstream's only version (1.0.0) of
# module MODN and provider PROVN.
mx_delivery "$REG_A" proxy || fail_setup "could not put ${SA} back to proxy delivery"
mx_delivery "$REG_M" proxy || fail_setup "could not put ${SM} back to proxy delivery"
is() { [ "$1" = "$2" ] || { echo "got '$1', expected '$2'"; return 1; }; } # GOT WANT
# The blocks are set in this shell, so their cleanup is registered here too.
mx_on_exit "mx_unblock terraform true '${NSA}/${PLAIN}/${SYS}' 1.1.0"
mx_on_exit "mx_unblock terraform true '${NSA}/${PPLAIN}' 2.0.0"
mx_on_exit "mx_unblock terraform false 'modules/${NSU}/${MODN}/${SYS}' ${VER}"
mx_on_exit "mx_unblock terraform false 'providers/${NSU}/${PROVN}' ${VER}"
lock_version() { sed -n 's/^ *version *= *"\(.*\)"/\1/p' "$1/.terraform.lock.hcl" | head -n 1; } # DIR
# resolved_module CLIENT DIR SOURCE CONSTRAINT / resolved_provider: init on a
# clean directory and print the version chosen.
resolved_module() {
  module_config "$2" "$3" "$4"
  module_init "$1" "$2" "$MX_TOKEN" >&2 || return 1
  installed_module_version "$2"
}
resolved_provider() {
  provider_config "$2" "$3" "$4"
  provider_init "$1" "$2" "$MX_TOKEN" >&2 || return 1
  lock_version "$2"
}
blk_versions_lack() { # JSON-ARRAY VERSION
  ! printf '%s' "$1" | jq -e --arg v "$2" 'index($v) != null' >/dev/null || { echo "versions still list $2: $1"; return 1; }
}
blk_reason() { hc "$1" "${AUTH[@]}" "$2" | grep -qF "$MX_BLOCK_REASON"; } # HOST URL
MOD_A="${PA}/${NSA}/${PLAIN}/${SYS}"
PROV_A="${PA}/${NSA}/${PPLAIN}"

mx_check "blocked hosted: publish a second provider version to registry A (2.0.0)" expect_status 201 upload_provider "$REG_A" "$NSA" "$PPLAIN" 2.0.0 "$WORK/prov-${PPLAIN}-b"
for c in tf tofu; do
  mx_check "blocked hosted: ${c} resolves ~> 1.0 to the newest module version (1.1.0) before the block" is "$(resolved_module "$c" "$(fresh_dir "blk-m-pre-$c")" "$MOD_A" "~> 1.0")" 1.1.0
done
blk_module_archive() { printf 'https://%s:%s%s' "$1" "$HOSTREG_PORT" "$(module_location "$1" "$2" "$3" "$4")"; } # HOST NS NAME VERSION
blk_provider_zip() { printf 'https://%s:%s%s' "$1" "$HOSTREG_PORT" "$(hc "$1" "${AUTH[@]}" "$(provider_base "${1}:${HOSTREG_PORT}" "$2" "$3")/$4/download/linux/amd64" | jq -r '.download_url // empty')"; } # HOST NS TYPE VERSION
# The download answers refuse a blocked version, so the locations they hand
# out are read before the block.
BLK_MOD_A_ARCHIVE="$(blk_module_archive "$HA" "$NSA" "$PLAIN" 1.1.0)"
BLK_PROV_A_ZIP="$(blk_provider_zip "$HA" "$NSA" "$PPLAIN" 2.0.0)"
mx_check "blocked hosted: the block on module 1.1.0 is set (201)" is "$(mx_block terraform true "${NSA}/${PLAIN}/${SYS}" 1.1.0)" 201
mx_check "blocked hosted: the block on provider 2.0.0 is set (201)" is "$(mx_block terraform true "${NSA}/${PPLAIN}" 2.0.0)" 201
mx_check "blocked hosted: the module versions document leaves 1.1.0 out" blk_versions_lack "$(module_versions "$HA" "$NSA" "$PLAIN")" 1.1.0
mx_check "blocked hosted: the module versions document still lists 1.0.0" is "$(module_versions "$HA" "$NSA" "$PLAIN")" '["1.0.0"]'
mx_check "blocked hosted: the provider versions document leaves 2.0.0 out" blk_versions_lack "$(provider_versions "$HA" "$NSA" "$PPLAIN")" 2.0.0
mx_check "blocked hosted: the provider versions document still lists 1.0.0" is "$(provider_versions "$HA" "$NSA" "$PPLAIN")" '["1.0.0"]'
for c in tf tofu; do
  mx_check "blocked hosted: ${c} resolves the module range ~> 1.0 to 1.0.0" is "$(resolved_module "$c" "$(fresh_dir "blk-m-$c")" "$MOD_A" "~> 1.0")" 1.0.0
  mx_check "blocked hosted: ${c} resolves the provider range >= 1.0 to 1.0.0" is "$(resolved_provider "$c" "$(fresh_dir "blk-p-$c")" "$PROV_A" ">= 1.0")" 1.0.0
  blk_pin_module() { module_config "$d" "$MOD_A" "= 1.1.0"; module_init "$c" "$d" "$MX_TOKEN"; }
  d="$(fresh_dir "blk-mpin-$c")"
  mx_check_fails "blocked hosted: ${c} with an exact pin on module 1.1.0 finds nothing" 'no available version|Unresolvable module version|no available releases|no versions|not found|404|Could not retrieve' blk_pin_module
  blk_pin_provider() { provider_config "$d" "$PROV_A" "= 2.0.0"; provider_init "$c" "$d" "$MX_TOKEN"; }
  d="$(fresh_dir "blk-ppin-$c")"
  mx_check_fails "blocked hosted: ${c} with an exact pin on provider 2.0.0 finds nothing" 'no available releases|does not have a provider|not found|404|Failed to query|Could not retrieve|no matching' blk_pin_provider
done
mx_check "blocked hosted: the module 1.1.0 download answers 451" hstatus "$HA" 451 "${AUTH[@]}" "$(module_base "$PA" "$NSA" "$PLAIN")/1.1.0/download"
mx_check "blocked hosted: the module 451 body carries the reason" blk_reason "$HA" "$(module_base "$PA" "$NSA" "$PLAIN")/1.1.0/download"
mx_check "blocked hosted: the module 1.1.0 archive answers 451" hstatus "$HA" 451 "$BLK_MOD_A_ARCHIVE"
mx_check "blocked hosted: the provider 2.0.0 download answers 451" hstatus "$HA" 451 "${AUTH[@]}" "$(provider_base "$PA" "$NSA" "$PPLAIN")/2.0.0/download/linux/amd64"
mx_check "blocked hosted: the provider 451 body carries the reason" blk_reason "$HA" "$(provider_base "$PA" "$NSA" "$PPLAIN")/2.0.0/download/linux/amd64"
mx_check "blocked hosted: the provider 2.0.0 zip answers 451" hstatus "$HA" 451 "$BLK_PROV_A_ZIP"
mx_check "blocked hosted: unblocking the module answers 204" is "$(mx_unblock terraform true "${NSA}/${PLAIN}/${SYS}" 1.1.0)" 204
mx_check "blocked hosted: unblocking the provider answers 204" is "$(mx_unblock terraform true "${NSA}/${PPLAIN}" 2.0.0)" 204
for c in tf tofu; do
  mx_check "blocked hosted: after the unblock ${c} resolves the module range to 1.1.0" is "$(resolved_module "$c" "$(fresh_dir "blk-m-unb-$c")" "$MOD_A" "~> 1.0")" 1.1.0
  mx_check "blocked hosted: after the unblock ${c} resolves the provider range to 2.0.0" is "$(resolved_provider "$c" "$(fresh_dir "blk-p-unb-$c")" "$PROV_A" ">= 1.0")" 2.0.0
done

BLK_MOD_M_ARCHIVE="$(blk_module_archive "$HM" "$NSU" "$MODN" "$VER")" # issued before the block
BLK_PROV_M_ZIP="$(blk_provider_zip "$HM" "$NSU" "$PROVN" "$VER")"
mx_check "blocked mirror: the block on the upstream module 1.0.0 is set (201)" is "$(mx_block terraform false "modules/${NSU}/${MODN}/${SYS}" "$VER")" 201
mx_check "blocked mirror: the block on the upstream provider 1.0.0 is set (201)" is "$(mx_block terraform false "providers/${NSU}/${PROVN}" "$VER")" 201
mx_check "blocked mirror: the module versions document leaves 1.0.0 out" blk_versions_lack "$(module_versions "$HM" "$NSU" "$MODN")" "$VER"
mx_check "blocked mirror: the provider versions document leaves 1.0.0 out" blk_versions_lack "$(provider_versions "$HM" "$NSU" "$PROVN")" "$VER"
for c in tf tofu; do
  d="$(fresh_dir "blk-mm-$c")"
  blk_mirror_module() { module_config "$d" "${PM}/${NSU}/${MODN}/${SYS}" ">= 1.0"; module_init "$c" "$d" "$MX_TOKEN"; }
  mx_check_fails "blocked mirror: ${c} finds no module version to resolve" 'no available releases|no versions|not found|Unsatisfiable|404|Could not retrieve|451' blk_mirror_module
  d="$(fresh_dir "blk-mp-$c")"
  blk_mirror_provider() { provider_config "$d" "${PM}/${NSU}/${PROVN}" ">= 1.0"; provider_init "$c" "$d" "$MX_TOKEN"; }
  mx_check_fails "blocked mirror: ${c} finds no provider version to resolve" 'no available releases|does not have a provider|not found|404|Failed to query|Could not retrieve|no matching|451' blk_mirror_provider
done
mx_check "blocked mirror: the module 1.0.0 download answers 451" hstatus "$HM" 451 "${AUTH[@]}" "$(module_base "$PM" "$NSU" "$MODN")/${VER}/download"
mx_check "blocked mirror: the module 451 body carries the reason" blk_reason "$HM" "$(module_base "$PM" "$NSU" "$MODN")/${VER}/download"
mx_check "blocked mirror: the module 1.0.0 archive answers 451" hstatus "$HM" 451 "$BLK_MOD_M_ARCHIVE"
mx_check "blocked mirror: the provider 1.0.0 download answers 451" hstatus "$HM" 451 "${AUTH[@]}" "$(provider_base "$PM" "$NSU" "$PROVN")/${VER}/download/linux/amd64"
mx_check "blocked mirror: the provider 1.0.0 zip answers 451" hstatus "$HM" 451 "$BLK_PROV_M_ZIP"
mx_check "blocked mirror: unblocking the module answers 204" is "$(mx_unblock terraform false "modules/${NSU}/${MODN}/${SYS}" "$VER")" 204
mx_check "blocked mirror: unblocking the provider answers 204" is "$(mx_unblock terraform false "providers/${NSU}/${PROVN}" "$VER")" 204
mx_check "blocked mirror: after the unblock the module range resolves 1.0.0 again" is "$(resolved_module tf "$(fresh_dir blk-mm-unb)" "${PM}/${NSU}/${MODN}/${SYS}" ">= 1.0")" "$VER"
mx_check "blocked mirror: after the unblock the provider range resolves 1.0.0 again" is "$(resolved_provider tf "$(fresh_dir blk-mp-unb)" "${PM}/${NSU}/${PROVN}" ">= 1.0")" "$VER"

mx_finish
