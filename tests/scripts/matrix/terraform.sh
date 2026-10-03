#!/usr/bin/env bash
# Real terraform and OpenTofu against kurra's hosted Terraform registries,
# addressed by hostname (<slug>.kurra.test on the registry listener):
#   - discovery is public and root-relative; module and provider routes need a
#     token of the registry's tenant
#   - the module download answer is 204 with a root-relative X-Terraform-Get
#     that carries `archive=tar.gz` (go-getter cannot unpack the archive
#     without it) and `checksum=sha256:`; the archive route needs no
#     Authorization (the clients send none) and answers HEAD and GET
#   - `terraform init` and `tofu init` install a hosted module and a hosted
#     provider (signed with a throwaway key kurra only ever sees the public half
#     of); a wrong token fails
#   - a hosted registry answers 404 for what it does not hold and never reaches
#     registry.terraform.io; a release cannot be uploaded twice
# No external traffic: the module and the provider are tiny fakes uploaded
# through the admin API to the tenant's own storage. The throwaway registry is
# removed on exit and the isolated stack afterwards.
#
# The registry hostname has to resolve to this machine and its certificate has
# to be trusted, so the clients run in containers with --add-host and the
# stack's wildcard certificate as their CA file.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

TF_IMG="hashicorp/terraform:latest"
TOFU_IMG="ghcr.io/opentofu/opentofu:minimal"
mx_pull "$TF_IMG"
mx_pull "$TOFU_IMG"
mx_init

HOSTREG_PORT="${MX_PORT_HOSTREG:-18443}"
CA="${MX_STATE}/registry-tls/cert.pem"
if [ ! -f "$CA" ]; then
  echo "no registry certificate at ${CA}: run 'make test-clients-stack-up'" >&2
  exit 2
fi

RUNID="${MX_RUN//[^0-9]/}"
SLUG="mx${RUNID}"
NAME="mx${RUNID}"
VER="1.0.0"
WORK="$(mktemp -d)"
GNUPGHOME="$(mktemp -d /tmp/kmxg.XXXXXX)"
export GNUPGHOME
mx_on_exit "rm -rf '${WORK}' '${GNUPGHOME}'"

# The throwaway hosted registry, created through the admin API and removed on
# exit. Created here, not inside mx_check, so its id and hostname survive.
REG_ID=""
mx_on_exit 'if [ -n "$REG_ID" ]; then mx_api -o /dev/null -X DELETE "/api/v1/tenants/${MX_TENANT_ID}/registries/${REG_ID}"; fi'
CREATED="$(mx_api -X POST -d "{\"ecosystem\":\"terraform\",\"kind\":\"hosted\",\"slug\":\"${SLUG}\"}" \
  "/api/v1/tenants/${MX_TENANT_ID}/registries")"
REG_ID="$(printf '%s' "$CREATED" | jq -r '.id // empty')"
HOST="$(printf '%s' "$CREATED" | jq -r '.hostname // empty')"
if [ -z "$REG_ID" ] || [ -z "$HOST" ]; then
  echo "creating the hosted registry answered: ${CREATED}" >&2
  echo "(the stack needs the hosted_registry license and KURRA_REGISTRY_BASE_DOMAIN: make test-clients-stack-up)" >&2
  exit 2
fi
echo "setup: hosted Terraform registry ${HOST}"
HOSTPORT="${HOST}:${HOSTREG_PORT}"

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'
}
MODULES_URL="/api/v1/tenants/${MX_TENANT_ID}/registries/${REG_ID}/terraform-modules"
PROVIDERS_URL="/api/v1/tenants/${MX_TENANT_ID}/registries/${REG_ID}/terraform-providers"

# hcurl ARGS...: curl from the host, the registry hostname pointed at it (the
# registry certificate is the matrix's own and is verified).
hcurl() { curl -sS --cacert "$CA" --resolve "${HOST}:${HOSTREG_PORT}:127.0.0.1" "$@"; }
hstatus() {
  local expected="$1" got
  shift
  got="$(hcurl -o /dev/null -w '%{http_code}' "$@")"
  [ "$got" = "$expected" ] || { echo "expected HTTP ${expected}, got ${got} for: $*"; return 1; }
}
AUTH=(-H "Authorization: Bearer ${MX_TOKEN}")

mkdir -p "$WORK/mod"
echo 'output "hello" { value = "matrix" }' >"$WORK/mod/main.tf"
(cd "$WORK/mod" && tar -czf ../module.tar.gz main.tf)

upload_module() {
  local version="$1" code
  code="$(mx_api_form -o /dev/null -w '%{http_code}' -X POST -F namespace=kurra -F "name=${NAME}" -F system=aws \
    -F "version=${version}" -F "archive=@${WORK}/module.tar.gz" "${MODULES_URL}")"
  echo "$code"
}
upload_ok() { [ "$(upload_module "$1")" = 201 ]; }
mx_check "setup: upload a hosted module through the admin API" upload_ok "$VER"
mx_check "kurra: re-uploading the version is refused (409)" test "$(upload_module "$VER")" = 409
mx_check "kurra: the same release with build metadata is refused (409)" test "$(upload_module "${VER}+rebuild")" = 409

BASE="https://${HOSTPORT}/terraform/modules/v1/kurra/${NAME}/aws"
mx_check "kurra: discovery is public and root-relative" bash -c "
  curl -sS --cacert '${CA}' --resolve '${HOST}:${HOSTREG_PORT}:127.0.0.1' 'https://${HOSTPORT}/.well-known/terraform.json' \
    | jq -e '.\"modules.v1\" == \"/terraform/modules/v1/\" and .\"providers.v1\" == \"/terraform/providers/v1/\"'"
mx_check "kurra: a request without a token answers 401" hstatus 401 "${BASE}/versions"
mx_check "kurra: versions answer 200 with a token" hstatus 200 "${AUTH[@]}" "${BASE}/versions"
mx_check "kurra: module download answers 204" hstatus 204 "${AUTH[@]}" "${BASE}/${VER}/download"

location() {
  hcurl -D - -o /dev/null "${AUTH[@]}" "${BASE}/${VER}/download" | tr -d '\r' | awk -F': ' 'tolower($1)=="x-terraform-get" {print $2}'
}
has_hint() {
  local u
  u="$(location)"
  printf '%s' "$u" | grep -Eq '^/terraform/modules/v1/archive/.*[?&]archive=tar\.gz' &&
    printf '%s' "$u" | grep -Eq '[?&]checksum=sha256:[0-9a-f]{64}' || { echo "X-Terraform-Get: ${u}"; return 1; }
}
mx_check "kurra: X-Terraform-Get is root-relative with archive= and checksum=" has_hint
archive_head() {
  local h
  h="$(hcurl -I "https://${HOSTPORT}$(location)")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "kurra: HEAD on the archive URL answers 200 with Content-Length (no Authorization)" archive_head
archive_get() { hstatus 200 "https://${HOSTPORT}$(location)"; }
mx_check "kurra: GET on the archive URL answers 200 (no Authorization)" archive_get
edited_url() { hstatus 401 "https://${HOSTPORT}$(location | sed "s#/archive/kurra/${NAME}/#/archive/kurra/other/#")"; }
mx_check "kurra: an archive URL edited to name another module is refused (401)" edited_url
mx_check "kurra: a module the registry does not have is a 404, not a public fetch" \
  hstatus 404 "${AUTH[@]}" "https://${HOSTPORT}/terraform/modules/v1/hashicorp/consul/aws/versions"

# tf_run IMAGE ENTRYPOINT-OR-EMPTY DIR ARGS...: a client container with the
# registry hostname pointed at the host and the matrix certificate as its CA.
tf_run() {
  local image="$1" bin="$2" dir="$3"
  shift 3
  local args=(--rm --label "kurra-matrix=${MX_RUN}" --add-host "${HOST}:host-gateway"
    -v "${dir}:/work" -w /work -v "${CA}:/ca.pem:ro" --tmpfs /tmp
    -e SSL_CERT_FILE=/ca.pem -e TF_CLI_CONFIG_FILE=/work/tfrc -e TF_IN_AUTOMATION=1 -e TF_INPUT=0 -e CHECKPOINT_DISABLE=1)
  if [ -n "$bin" ]; then args+=(--entrypoint "$bin"); fi
  docker run "${args[@]}" "$image" "$@"
}
write_tfrc() { printf 'credentials "%s" {\n  token = "%s"\n}\n' "$HOSTPORT" "$1" >"$2/tfrc"; }

MODDIR="$WORK/use-module"
mkdir -p "$MODDIR"
cat >"$MODDIR/main.tf" <<EOF
module "m" {
  source  = "${HOSTPORT}/kurra/${NAME}/aws"
  version = "${VER}"
}
EOF
module_init() {
  local image="$1" bin="$2" token="$3"
  write_tfrc "$token" "$MODDIR"
  rm -rf "$MODDIR/.terraform" "$MODDIR/.terraform.lock.hcl"
  tf_run "$image" "$bin" "$MODDIR" init -no-color
  test -f "$MODDIR/.terraform/modules/m/main.tf"
}
mx_check "terraform init installs the hosted module (?archive= and checksum=)" module_init "$TF_IMG" "" "$MX_TOKEN"
mx_check_fails "terraform init with a wrong token is rejected" '401|Unauthorized|credentials' module_init "$TF_IMG" "" "cg_wrong"
mx_check "tofu init installs the hosted module (?archive= and checksum=)" module_init "$TOFU_IMG" "/usr/local/bin/tofu" "$MX_TOKEN"

# Provider: needs gpg to sign SHA256SUMS the way a tenant's CI does. kurra only
# ever gets the public key.
if ! command -v gpg >/dev/null 2>&1 || ! command -v zip >/dev/null 2>&1; then
  mx_skip "hosted provider install" "gpg and zip are needed to build a signed release"
else
  gpg --batch --passphrase '' --quick-gen-key "kurra matrix <matrix@example.test>" rsa2048 sign never >/dev/null 2>&1
  PUBKEY="$(gpg --armor --export)"
  register_key() {
    local code
    code="$(printf '%s' "$PUBKEY" | jq -Rs '{public_key: ., label: "matrix"}' |
      mx_api -o /dev/null -w '%{http_code}' -X POST -d @- "/api/v1/tenants/${MX_TENANT_ID}/registries/${REG_ID}/signing-keys")"
    [ "$code" = 201 ] || { echo "registering the key answered ${code}"; return 1; }
  }
  mx_check "setup: register the public signing key on the registry" register_key

  PROV="$WORK/provider"
  mkdir -p "$PROV"
  printf '#!/bin/sh\nexit 0\n' >"$PROV/terraform-provider-matrix_v${VER}"
  : >"$PROV/SHA256SUMS"
  for platform in linux_amd64 linux_arm64; do
    (cd "$PROV" && zip -q "terraform-provider-matrix_${VER}_${platform}.zip" "terraform-provider-matrix_v${VER}")
  done
  for z in "$PROV"/terraform-provider-matrix_${VER}_*.zip; do
    printf '%s  %s\n' "$(sha256_of "$z")" "$(basename "$z")" >>"$PROV/SHA256SUMS"
  done
  # --detach-sign without --armor: the binary signature both clients require.
  gpg --batch --yes --detach-sign -o "$PROV/SHA256SUMS.sig" "$PROV/SHA256SUMS"

  upload_provider() {
    mx_api_form -o /dev/null -w '%{http_code}' -X POST -F namespace=kurra -F type=matrix -F "version=${VER}" -F protocols=5.0 \
      -F "shasums=@${PROV}/SHA256SUMS" -F "shasums_sig=@${PROV}/SHA256SUMS.sig" \
      -F "package=@${PROV}/terraform-provider-matrix_${VER}_linux_amd64.zip" \
      -F "package=@${PROV}/terraform-provider-matrix_${VER}_linux_arm64.zip" "${PROVIDERS_URL}"
  }
  mx_check "setup: upload a signed hosted provider through the admin API" test "$(upload_provider)" = 201
  mx_check "kurra: re-uploading the provider version is refused (409)" test "$(upload_provider)" = 409
  PBASE="https://${HOSTPORT}/terraform/providers/v1/kurra/matrix"
  mx_check "kurra: provider download metadata carries the signing key and relative URLs" bash -c "
    curl -sS --cacert '${CA}' --resolve '${HOST}:${HOSTREG_PORT}:127.0.0.1' -H 'Authorization: Bearer ${MX_TOKEN}' \
      '${PBASE}/${VER}/download/linux/amd64' \
      | jq -e '(.download_url | startswith(\"/terraform/providers/v1/archive/\")) and (.signing_keys.gpg_public_keys | length == 1) and (.shasum | length == 64)'"

  PROVDIR="$WORK/use-provider"
  mkdir -p "$PROVDIR"
  cat >"$PROVDIR/main.tf" <<EOF
terraform {
  required_providers {
    matrix = {
      source  = "${HOSTPORT}/kurra/matrix"
      version = "${VER}"
    }
  }
}
EOF
  provider_init() {
    local image="$1" bin="$2" token="$3"
    write_tfrc "$token" "$PROVDIR"
    rm -rf "$PROVDIR/.terraform" "$PROVDIR/.terraform.lock.hcl"
    tf_run "$image" "$bin" "$PROVDIR" init -no-color
    test -f "$PROVDIR/.terraform.lock.hcl"
  }
  mx_check "terraform init installs the hosted provider (signature and checksum verified)" provider_init "$TF_IMG" "" "$MX_TOKEN"
  mx_check "tofu init installs the hosted provider (signature and checksum verified)" provider_init "$TOFU_IMG" "/usr/local/bin/tofu" "$MX_TOKEN"
  mx_check_fails "terraform init of the provider with a wrong token is rejected" '401|Unauthorized|credentials|Failed' \
    provider_init "$TF_IMG" "" "cg_wrong"
fi

mx_finish
