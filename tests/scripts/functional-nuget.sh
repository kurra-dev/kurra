#!/usr/bin/env bash
# Scripted version of tests/nuget/README.md's curl walkthrough — the
# part actually verified against a running server. The dotnet-CLI path
# in that README is explicitly unverified (kurra's /nuget routes accept
# only a bearer token today; standard NuGet.Config credentials send
# Basic by convention), so it isn't scripted here.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/nuget/v3/index.json"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg" # cache miss

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/nuget/v3-flatcontainer/newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg" # cache hit

assert_cache_hit nuget
