#!/usr/bin/env bash
# Scripted version of tests/terraform/README.md's "Local dev stack" path:
# real `terraform init` against a Terraform mirror registry made for the
# run, twice, so the second provider download is a cache hit.
#
# A Terraform registry is addressed by hostname (<slug>.<registry base
# domain>), served through the dev stack's ingress on KURRA_REGISTRY_PORT
# (the API's port) under local.kurra.dev. The client needs that name to
# resolve to this machine (*.local.kurra.dev is public DNS for 127.0.0.1)
# and the stack's certificate to be trusted: Terraform's registry client has
# no -insecure/skip-verify equivalent. The certificate covers
# *.local.kurra.dev, so on Linux installing it into the system CA store is
# enough (Terraform's Go TLS stack reads /etc/ssl/certs directly there; the
# macOS build validates against the keychain, which `make setup-dev` handles).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

echo "1. Creating a Terraform mirror registry"
registry_id="$(create_mirror terraform "$(functional_slug terraform)" https://registry.terraform.io)"
on_exit_delete_registry "$registry_id"
host="$(registry_hostname "$registry_id")"
[ -n "$host" ] || { echo "the Terraform mirror has no hostname: is the stack's registry base domain set?" >&2; exit 1; }
hostport="${host}:${KURRA_REGISTRY_PORT}"

echo "2. Making ${host} resolve here and trusting the stack's certificate"
if ! getent hosts "$host" >/dev/null 2>&1; then
  echo "127.0.0.1 ${host}" | sudo tee -a /etc/hosts >/dev/null
fi
if [ "$(uname -s)" != "Darwin" ]; then
  sudo cp "$KURRA_CA_FILE" /usr/local/share/ca-certificates/kurra-dev-tls.crt
  sudo update-ca-certificates
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"; _functional_cleanup' EXIT
sed "s/KURRA_TERRAFORM_HOST/${hostport}/" tests/terraform/versions.tf >"$work/versions.tf"
cp tests/terraform/main.tf "$work/main.tf"
cat >"$work/credentials.tfrc.json" <<EOF
{"credentials": {"${hostport}": {"token": "${KURRA_TOKEN}"}}}
EOF
export TF_CLI_CONFIG_FILE="$work/credentials.tfrc.json"
cd "$work"

echo "3. Terraform init - cache miss"
terraform init # cache miss

echo "4. Purging .terraform and .terraform.lock.hcl"
rm -rf .terraform .terraform.lock.hcl

echo "5. Terraform init - cache hit"
terraform init # cache hit — fresh download-metadata call, same underlying archive

cd - >/dev/null
echo "6. Asserting cache hit"
assert_cache_hit terraform
