#!/usr/bin/env bash
# Scripted version of tests/terraform/README.md's "Publish flow" section
# (modules only — provider publish isn't implemented) — needs the
# hosted-registry license (entitlement.FeatureHostedRegistry), so
# `make dev-up-ee` running, not the unlicensed `make dev-up`. Verified live against a real dev-up-ee
# server; see that section for the walkthrough. Unlike the mirror's own
# functional-terraform.sh, this doesn't need the dev-tls cert trusted
# system-wide — every request here is a plain curl call (this suite's
# usual -k), not a real `terraform` binary.
#
# The version is timestamp-suffixed: an uploaded module version is
# immutable with no delete at all (unlike Maven/NuGet/PyPI's admin-API
# one), so a fixed version would 409 on any re-run against a persistent
# dev-db.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
version="1.0.$(date +%s)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "1. Building a module source archive for version ${version}"
echo 'resource "null_resource" "publish_test" {}' >"$work/main.tf"
(cd "$work" && tar -czf module.tar.gz main.tf)

echo "2. Uploading via the admin API - cache miss equivalent (first publish)"
assert_status 201 -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=${version}" \
  -F "archive=@${work}/module.tar.gz" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/terraform-modules"

echo "3. Reading the versions document back"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/terraform/modules/v1/kurra/publish-test/aws/versions"

echo "4. Following the download-metadata redirect to the signed archive URL"
archive_url="$(curl -sk -D - -o /dev/null -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/terraform/modules/v1/kurra/publish-test/aws/${version}/download" \
  | grep -i '^x-terraform-get:' | sed 's/^[Xx]-[Tt]erraform-[Gg]et: *//' | tr -d '\r')"
if [ -z "$archive_url" ]; then
  echo "no X-Terraform-Get header in the download-metadata response" >&2
  exit 1
fi

echo "5. Fetching the archive - no Authorization header needed, the signed token is the capability"
assert_status 200 "$archive_url"

echo "6. Re-uploading the same version is rejected (409 - immutable once published)"
assert_status 409 -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "namespace=kurra" -F "name=publish-test" -F "system=aws" -F "version=${version}" \
  -F "archive=@${work}/module.tar.gz" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/terraform-modules"

echo "7. Asserting usage recorded under the terraform-modules-published ecosystem"
assert_cache_hit terraform-modules-published

echo "Terraform module publish-flow functional test complete!"
echo "#################################################"
