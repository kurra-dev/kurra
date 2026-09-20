#!/usr/bin/env bash
# Scripted version of tests/nuget/README.md's "Publish flow" section —
# enterprise-only (entitlement.FeaturePrivateRegistry), needs
# `make dev-up-ee` running, not the OSS `make dev-up`. Verified live
# against a real dev-up-ee server; see that section for the walkthrough.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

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

echo "2. Pushing it - cache miss equivalent (first publish)"
assert_status 201 -X PUT -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "package=@${work}/PublishTest.1.0.0.nupkg" "${KURRA_BASE_URL}/nuget/v3/push"

echo "3. Reading it back via the flat-container route"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/nuget/v3-flatcontainer/publishtest/1.0.0/publishtest.1.0.0.nupkg"

echo "4. Re-pushing the same version is rejected (409 - immutable once pushed)"
assert_status 409 -X PUT -H "Authorization: Bearer ${KURRA_TOKEN}" \
  -F "package=@${work}/PublishTest.1.0.0.nupkg" "${KURRA_BASE_URL}/nuget/v3/push"

echo "5. Deleting - nuget delete's own wire protocol has a real delete, unlike Maven/PyPI"
assert_status 200 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/nuget/v3/push/publishtest/1.0.0"

echo "6. Asserting usage recorded under the nuget-published ecosystem"
assert_cache_hit nuget-published

echo "NuGet publish-flow functional test complete!"
echo "#################################################"
