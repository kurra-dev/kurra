#!/usr/bin/env bash
# Real terraform and OpenTofu against kurra's module registry (hosted
# modules; the 12de4b2 `?archive=` fix and the 50edd54 HEAD routes):
#   - the module download answer is 204 with an X-Terraform-Get URL that
#     carries `archive=<type>` (go-getter cannot unpack the archive without it)
#   - HEAD and GET on that archive URL answer 200, no Authorization needed
#   - `terraform init` and `tofu init` install the module through it; a wrong
#     token fails
# Terraform wants a dotted registry host, so the module source uses
# 127.0.0.1:8080 (the dev cert has that IP SAN). No external traffic: the module is a tiny archive uploaded through the
# admin API to the tenant's own storage. Terraform modules cannot be deleted
# (immutable by design), so each run leaves one version named after the run
# on the stack; the isolated stack is removed afterwards.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

TF_IMG="hashicorp/terraform:latest"
TOFU_IMG="ghcr.io/opentofu/opentofu:minimal"
mx_pull "$TF_IMG"
mx_pull "$TOFU_IMG"
mx_init

RUNID="${MX_RUN//[^0-9]/}"
NAME="mx${RUNID}"
VER="1.0.0"
WORK="$(mktemp -d)"
mx_on_exit "rm -rf '${WORK}'"
MODBASE="${MX_BASE}/terraform/modules/v1/kurra/${NAME}/aws"

mkdir -p "$WORK/mod"
echo 'output "hello" { value = "matrix" }' >"$WORK/mod/main.tf"
(cd "$WORK/mod" && tar -czf ../module.tar.gz main.tf)

upload() {
  local code
  code="$(mx_api_form -o /dev/null -w '%{http_code}' -X POST -F namespace=kurra -F "name=${NAME}" -F system=aws \
    -F "version=${VER}" -F "archive=@${WORK}/module.tar.gz" "/api/v1/tenants/${MX_TENANT_ID}/terraform-modules")"
  [ "$code" = 201 ] || { echo "upload answered ${code}"; return 1; }
}
mx_check "setup: upload a hosted module through the admin API" upload

mx_check "kurra: unauthenticated module download answers 401" mx_status 401 "${MODBASE}/${VER}/download"
mx_check "kurra: module download answers 204" \
  mx_status 204 -H "Authorization: Bearer ${MX_TOKEN}" "${MODBASE}/${VER}/download"

archive_url() {
  mx_header x-terraform-get -H "Authorization: Bearer ${MX_TOKEN}" "${MODBASE}/${VER}/download"
}
has_archive_hint() {
  local u
  u="$(archive_url)"
  printf '%s' "$u" | grep -Eq '[?&]archive=(tar\.gz|tgz|zip|tar)' || { echo "X-Terraform-Get: ${u}"; return 1; }
}
mx_check "kurra: X-Terraform-Get carries an archive=<type> hint" has_archive_hint

archive_head() {
  local u h
  u="$(archive_url)"
  h="$(mx_curl -I "$u")"
  printf '%s' "$h" | head -1 | grep -q ' 200' || { echo "$h"; return 1; }
  printf '%s' "$h" | grep -qi '^content-length: [1-9]' || { echo "$h"; return 1; }
}
mx_check "kurra: HEAD on the archive URL answers 200 with Content-Length (no Authorization)" archive_head
archive_get() { mx_status 200 "$(archive_url)"; }
mx_check "kurra: GET on the archive URL answers 200 (no Authorization)" archive_get

cat >"$WORK/main.tf" <<EOF
module "m" {
  source  = "127.0.0.1:8080/kurra/${NAME}/aws"
  version = "${VER}"
}
EOF
write_creds() {
  printf '{"credentials":{"127.0.0.1:8080":{"token":"%s"}}}' "$1" >"$WORK/credentials.tfrc.json"
}

# tf_init IMAGE ENTRYPOINT-OR-EMPTY TOKEN: fresh data dir, init, module installed.
tf_init() {
  local image="$1" bin="$2" token="$3"
  write_creds "$token"
  rm -rf "$WORK/.terraform" "$WORK/.terraform.lock.hcl"
  MX_ARGS=(-v "${WORK}:/work" -w /work --tmpfs /tmp -e TF_CLI_CONFIG_FILE=/work/credentials.tfrc.json -e TF_IN_AUTOMATION=1 -e TF_INPUT=0)
  if [ -n "$bin" ]; then MX_ARGS+=(--entrypoint "$bin"); fi
  mx_client "tf-${bin##*/}" "$image" init -no-color
  test -f "$WORK/.terraform/modules/m/main.tf"
}

mx_check "terraform init installs the module via ?archive= (HEAD + GET)" tf_init "$TF_IMG" "" "$MX_TOKEN"
mx_check_fails "terraform init with a wrong token is rejected" '401|Unauthorized|authentication|credentials' \
  tf_init "$TF_IMG" "" "cg_wrong"
mx_check "tofu init installs the module via ?archive= (HEAD + GET)" tf_init "$TOFU_IMG" "/usr/local/bin/tofu" "$MX_TOKEN"

mx_finish
