#!/usr/bin/env bash
# Scripted version of tests/gomod/README.md's "Publish flow" section —
# needs the hosted-registry license (entitlement.FeatureHostedRegistry),
# so `make dev-up EDITION=enterprise` running, not the unlicensed `make dev-up`. The script
# creates a hosted Go registry for its run and removes it on exit.
# Unlike the mirror's own functional-gomod.sh, this needs no real `go`
# CLI and isn't affected by its plain-HTTP credential refusal — the
# write side is a kurra-native /api/v1 admin endpoint, not a GOPROXY
# route, and every read below is a plain curl call.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
module_path="example.com/kurra/publish-test"
version="v1.0.$(date +%s)"
slug="func-go-$$"
work="$(mktemp -d)"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "0. Creating a hosted Go registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"go\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
upload_url="${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/go-modules"
registry_url="${KURRA_BASE_URL}/go/${slug}"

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
  "${upload_url}"

echo "3. Reading @v/list back"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${registry_url}/${module_path}/@v/list"

echo "4. Reading @v/${version}.zip back"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${registry_url}/${module_path}/@v/${version}.zip"

echo "5. Re-uploading the same version is rejected (409 - immutable once published)"
assert_status 409 -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "module=${module_path}" -F "version=${version}" \
  -F "zip=@${work}/module.zip" \
  "${upload_url}"

echo "6. A module the registry does not have is a 404, never a fetch from the public proxy"
assert_status 404 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${registry_url}/github.com/pkg/errors/@v/list"

echo "7. The routes without a registry slug no longer exist"
assert_status 404 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/go/${module_path}/@v/list"

echo "8. Asserting usage recorded under the go-published ecosystem"
assert_cache_hit go-published

echo "Go module publish-flow functional test complete!"
echo "#################################################"
