#!/usr/bin/env bash
# Scripted version of tests/terraform/README.md's "Local dev stack" path
# — real `terraform init` against a running kurra, confirmed working
# there against a real v1.15.8 binary.
#
# Terraform's registry client has no -insecure/skip-verify equivalent —
# dev-up's self-signed cert has to be genuinely trusted, not just curl
# -k'd around like this suite's other scripts. On Linux (unlike the
# macOS keychain dance the README documents for local dev — that build
# is cgo-linked and ignores SSL_CERT_*/insecure flags entirely),
# installing the cert into the system CA store is enough: Terraform's Go
# TLS stack reads /etc/ssl/certs directly on this platform.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

sudo cp deploy/dev-tls/cert.pem /usr/local/share/ca-certificates/kurra-dev-tls.crt
sudo update-ca-certificates

cd tests/terraform

echo "1. Configuring terraform credentials.tfrc.json"
rm -rf .terraform .terraform.lock.hcl credentials.tfrc.json
sed "s/KURRA_TOKEN_PLACEHOLDER/${KURRA_TOKEN}/" credentials.tfrc.json.tmpl >credentials.tfrc.json
export TF_CLI_CONFIG_FILE="$PWD/credentials.tfrc.json"
trap 'rm -f "$PWD/credentials.tfrc.json"' EXIT

echo "2. Terraform init - cache miss"
terraform init # cache miss

echo "3. Purging .terraform and .terraform.lock.hcl"
rm -rf .terraform .terraform.lock.hcl

echo "4. Terraform init - cache hit"
terraform init # cache hit — fresh download-metadata call, same underlying archive

echo "5. Asserting cache hit"
assert_cache_hit terraform
