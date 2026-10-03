#!/usr/bin/env bash
# Every pull route requires a credential — bearer token (npm/nuget/...),
# Basic-by-convention (maven), or OCI's challenge-response flow (docker)
# — see internal/api/auth_middleware.go and oci.go. Every other
# functional-*.sh script only ever exercises the authenticated path, so
# an accidental auth bypass on one route wouldn't be caught by the rest
# of this suite. This asserts 401 across each of those three auth
# shapes with no Authorization header at all.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

echo "1. npm (bearer) - tarball fetch with no Authorization header"
assert_status 401 "${KURRA_BASE_URL}/npm/npmjs/left-pad/-/left-pad-1.3.0.tgz"

echo "2. NuGet (bearer) - flat-container fetch with no Authorization header"
assert_status 401 "${KURRA_BASE_URL}/nuget/nuget-org/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg"

echo "3. Maven (Basic-by-convention) - artifact fetch with no Authorization header"
assert_status 401 "${KURRA_BASE_URL}/maven/maven-central/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom"

echo "4. OCI (challenge-response) - manifest fetch with no Authorization header"
assert_status 401 "${KURRA_OCI_URL}/v2/library/hello-world/manifests/latest"

echo "Auth conformance test complete!"
echo "#############################"
