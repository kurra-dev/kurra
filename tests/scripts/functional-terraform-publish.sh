#!/usr/bin/env bash
# Scripted version of tests/terraform/README.md's "Publish flow" section —
# needs the hosted-registry license (entitlement.FeatureHostedRegistry), so
# `make dev-up EDITION=enterprise` running, not the unlicensed `make dev-up`. The script
# creates a hosted Terraform registry for its run and removes it on exit.
#
# Every request is a plain curl call (this suite's usual -k), so the dev
# certificate does not have to be trusted. The registry is addressed by
# hostname (<slug>.<registry base domain>, served by the listener on
# KURRA_REGISTRY_PORT), which curl is pointed at 127.0.0.1 with --resolve.
# Provider uploads need a registered signing key and a signature, which this
# script does not make; it only checks that an upload to a registry with no
# key is refused. The real terraform and tofu clients are covered by
# tests/scripts/matrix/terraform.sh.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

registry_port="${KURRA_REGISTRY_PORT:-8443}"
base_domain="${KURRA_REGISTRY_BASE_DOMAIN:-local.kurra.dev}"
tenant_id="$(kurra_tenant_id)"
version="1.0.$(date +%s)"
slug="func-tf-$$"
host="${slug}.${base_domain}"
registry_url="https://${host}:${registry_port}"
resolve=(--resolve "${host}:${registry_port}:127.0.0.1")
auth=(-H "Authorization: Bearer ${KURRA_TOKEN}")
work="$(mktemp -d)"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE "${auth[@]}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "0. Creating a hosted Terraform registry (${host})"
registry_id="$(curl -sk -X POST "${auth[@]}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"terraform\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise and a registry base domain)" >&2; exit 1; }
modules_url="${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/terraform-modules"
providers_url="${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/terraform-providers"

echo "1. Building a module source archive for version ${version}"
echo 'resource "null_resource" "publish_test" {}' >"$work/main.tf"
(cd "$work" && tar -czf module.tar.gz main.tf)

echo "2. Uploading via the admin API - cache miss equivalent (first publish)"
assert_status 201 -X POST "${auth[@]}" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=${version}" \
  -F "archive=@${work}/module.tar.gz" \
  "${modules_url}"

echo "3. Service discovery of the registry hostname (no token)"
assert_status 200 "${resolve[@]}" "${registry_url}/.well-known/terraform.json"

echo "4. Reading the versions document back"
assert_status 200 "${resolve[@]}" "${auth[@]}" \
  "${registry_url}/terraform/modules/v1/kurra/publish-test/aws/versions"

echo "5. Following the download-metadata redirect to the archive URL"
location="$(curl -sk -D - -o /dev/null "${resolve[@]}" "${auth[@]}" \
  "${registry_url}/terraform/modules/v1/kurra/publish-test/aws/${version}/download" \
  | grep -i '^x-terraform-get:' | sed 's/^[Xx]-[Tt]erraform-[Gg]et: *//' | tr -d '\r')"
if [ -z "$location" ]; then
  echo "no X-Terraform-Get header in the download-metadata response" >&2
  exit 1
fi
case "$location" in
  /terraform/modules/v1/archive/*archive=tar.gz*checksum=sha256:*) ;;
  *) echo "unexpected X-Terraform-Get: ${location}" >&2; exit 1 ;;
esac

echo "6. Fetching the archive - no Authorization header needed, the signed token is the capability"
assert_status 200 "${resolve[@]}" "${registry_url}${location}"

echo "7. Re-uploading the same version, or the same release with build metadata, is rejected (409)"
assert_status 409 -X POST "${auth[@]}" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=${version}" \
  -F "archive=@${work}/module.tar.gz" \
  "${modules_url}"
assert_status 409 -X POST "${auth[@]}" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=${version}+rebuild" \
  -F "archive=@${work}/module.tar.gz" \
  "${modules_url}"

echo "8. A module the registry does not have is a 404, never a fetch from the public registry"
assert_status 404 "${resolve[@]}" "${auth[@]}" \
  "${registry_url}/terraform/modules/v1/hashicorp/consul/aws/versions"

echo "9. A provider upload to a registry with no signing key is refused (400)"
echo 'not a zip' >"$work/terraform-provider-demo_1.0.0_linux_amd64.zip"
echo "not a checksum list" >"$work/SHA256SUMS"
echo "not a signature" >"$work/SHA256SUMS.sig"
assert_status 400 -X POST "${auth[@]}" \
  -F "namespace=kurra" -F "type=demo" -F "version=1.0.0" \
  -F "shasums=@${work}/SHA256SUMS" -F "shasums_sig=@${work}/SHA256SUMS.sig" \
  -F "package=@${work}/terraform-provider-demo_1.0.0_linux_amd64.zip" \
  "${providers_url}"

echo "10. Asserting usage recorded under the terraform-modules-published ecosystem"
assert_cache_hit terraform-modules-published

echo "Terraform module publish-flow functional test complete!"
echo "#################################################"
