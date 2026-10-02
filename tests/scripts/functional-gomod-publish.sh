#!/usr/bin/env bash
# Scripted version of tests/gomod/README.md's "Publish flow" section —
# needs the hosted-registry license (entitlement.FeatureHostedRegistry),
# so `make dev-up-ee` running, not the unlicensed `make dev-up`. Verified live
# against a real dev-up-ee server; see that section for the walkthrough.
# Unlike the mirror's own functional-gomod.sh, this needs no real `go`
# CLI and isn't affected by its plain-HTTP credential refusal — the
# write side is a kurra-native /api/v1 admin endpoint, not a GOPROXY
# route, and every read below is a plain curl call.
#
# The version is timestamp-suffixed: Go's own immutability guarantee
# means an uploaded version can never change or be removed (there's no
# delete at all, unlike Maven/NuGet/PyPI's admin-API one), so a fixed
# version would 409 on any re-run against a persistent dev-db.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
module_path="example.com/kurra/publish-test"
version="v1.0.$(date +%s)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "1. Building a real module zip for ${module_path}@${version} (golang.org/x/mod/zip's own layout rules)"
mkdir -p "$work/${module_path}@${version}"
cat >"$work/${module_path}@${version}/go.mod" <<EOF
module ${module_path}

go 1.21
EOF
# -D: no directory entries — every zip entry must itself start with
# "<module>@<version>/", which a bare "example.com/" entry doesn't.
(cd "$work" && zip -qrD module.zip "${module_path}@${version}")

echo "2. Uploading via the admin API - cache miss equivalent (first publish)"
assert_status 201 -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "module=${module_path}" -F "version=${version}" \
  -F "zip=@${work}/module.zip" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/go-modules"

echo "3. Reading @v/list back"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/go/${module_path}/@v/list"

echo "4. Reading @v/${version}.zip back"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/go/${module_path}/@v/${version}.zip"

echo "5. Re-uploading the same version is rejected (409 - immutable once published)"
assert_status 409 -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "module=${module_path}" -F "version=${version}" \
  -F "zip=@${work}/module.zip" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/go-modules"

echo "6. Asserting usage recorded under the go-published ecosystem"
assert_cache_hit go-published

echo "Go module publish-flow functional test complete!"
echo "#################################################"
