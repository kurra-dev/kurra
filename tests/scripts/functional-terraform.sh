#!/usr/bin/env bash
# Scripted version of tests/terraform/README.md's "Local dev stack" path:
# real `terraform init` against the Terraform mirror registry every tenant is
# seeded with, twice, so the second provider download is a cache hit.
#
# A Terraform registry is addressed by hostname (<slug>.<registry base
# domain>), served by the registry listener `make dev-up` starts on
# KURRA_REGISTRY_PORT (8443) under KURRA_REGISTRY_BASE_DOMAIN (local.kurra.dev).
# The client needs that name to resolve to this machine and the listener's
# certificate to be trusted: Terraform's registry client has no
# -insecure/skip-verify equivalent. The dev certificate `make dev-tls-cert`
# makes covers *.local.kurra.dev, so on Linux installing it into the system CA store
# is enough (Terraform's Go TLS stack reads /etc/ssl/certs directly there; the
# macOS build validates against the keychain, which `make setup-dev` handles).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

registry_port="${KURRA_REGISTRY_PORT:-8443}"
tenant_id="$(kurra_tenant_id)"

echo "1. Finding the tenant's Terraform mirror registry"
host="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries?ecosystem=terraform&kind=mirror" \
  | jq -r '.data[0].hostname // empty')"
if [ -z "$host" ]; then
  echo "no Terraform mirror registry: is KURRA_REGISTRY_BASE_DOMAIN set on the stack?" >&2
  exit 1
fi
hostport="${host}:${registry_port}"

echo "2. Making ${host} resolve here and trusting the dev certificate"
if ! getent hosts "$host" >/dev/null 2>&1; then
  echo "127.0.0.1 ${host}" | sudo tee -a /etc/hosts >/dev/null
fi
sudo cp deploy/dev-tls/cert.pem /usr/local/share/ca-certificates/kurra-dev-tls.crt
sudo update-ca-certificates

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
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
