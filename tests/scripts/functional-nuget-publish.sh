#!/usr/bin/env bash
# Scripted version of tests/nuget/README.md's "Publish flow" section: a
# package pushed to a hosted NuGet registry and read back. Needs a stack whose
# license grants the hosted-registry feature (`make dev-up EDITION=enterprise`). The script
# creates a hosted registry for its run and removes it on exit. The real
# dotnet client is exercised by the matrix (make test-clients-run E=nuget).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

work="$(mktemp -d)"
tenant_id="$(kurra_tenant_id)"
slug="func-nuget-$$"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "0. Creating a hosted NuGet registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"nuget\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
hosted="${KURRA_BASE_URL}/nuget/${slug}"

echo "1. Building a real .nupkg (a zip with one .nuspec at its root)"
cat >"$work/PublishTest.nuspec" <<'EOF'
<?xml version="1.0"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">
  <metadata>
    <id>PublishTest</id>
    <version>1.0.0</version>
    <authors>kurra</authors>
    <description>kurra publish-flow smoke test</description>
  </metadata>
</package>
EOF
(cd "$work" && zip -q PublishTest.1.0.0.nupkg PublishTest.nuspec)

echo "2. Pushing it, as NuGet.Client does: X-NuGet-ApiKey, trailing slash"
assert_status 201 -X PUT -H "X-NuGet-ApiKey: ${KURRA_TOKEN}" \
  -F "package=@${work}/PublishTest.1.0.0.nupkg" "${hosted}/v3/push/"

echo "3. Reading it back via the flat-container route (the id is lowercase)"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${hosted}/v3-flatcontainer/publishtest/1.0.0/publishtest.1.0.0.nupkg"

echo "4. Re-pushing the same version is rejected (409 - immutable once pushed)"
assert_status 409 -X PUT -H "X-NuGet-ApiKey: ${KURRA_TOKEN}" \
  -F "package=@${work}/PublishTest.1.0.0.nupkg" "${hosted}/v3/push/"

echo "5. A package the registry does not have is a miss, never a fetch from nuget.org"
assert_status 404 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${hosted}/v3-flatcontainer/newtonsoft.json/index.json"

echo "6. nuget delete unlists: the version stays downloadable, search forgets it"
assert_status 204 -X DELETE -H "X-NuGet-ApiKey: ${KURRA_TOKEN}" "${hosted}/v3/push/publishtest/1.0.0"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${hosted}/v3-flatcontainer/publishtest/1.0.0/publishtest.1.0.0.nupkg"
hits="$(curl -sk -H "Authorization: Bearer ${KURRA_TOKEN}" "${hosted}/v3/search?q=publishtest" | jq -r '.totalHits')"
[ "$hits" = 0 ] || { echo "an unlisted package is still searchable (${hits} hits)" >&2; exit 1; }
assert_status 200 -X POST -H "X-NuGet-ApiKey: ${KURRA_TOKEN}" "${hosted}/v3/push/publishtest/1.0.0"

echo "7. Asserting usage recorded under the nuget-published ecosystem"
assert_cache_hit nuget-published

echo "NuGet publish-flow functional test complete!"
echo "#################################################"
