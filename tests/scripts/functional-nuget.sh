#!/usr/bin/env bash
# Scripted version of tests/nuget/README.md's curl walkthrough against a
# mirror of nuget.org made for the run: the service index, then a package
# fetched twice so the second one is served from kurra's cache. The real
# dotnet client is exercised by the matrix (make test-clients-run E=nuget).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

# Every NuGet URL carries a registry slug.
functional_mirror nuget https://api.nuget.org/v3/index.json
slug="$FUNCTIONAL_SLUG"
mirror="${KURRA_BASE_URL}/nuget/${slug}"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/v3/index.json"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg" # cache miss

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg" # cache hit

assert_cache_hit nuget
