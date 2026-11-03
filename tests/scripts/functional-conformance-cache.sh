#!/usr/bin/env bash
# Tightens the cache-hit/miss check every other functional-*.sh script
# already makes loosely (assert_cache_hit: "at least 1 hit somewhere
# for this ecosystem") into a check of the specific miss-then-hit shape:
# the first (cold) request must not be counted as a hit at all, and the
# second must be counted as exactly one. Uses NuGet's newtonsoft.json at
# 13.0.1 — a real, small package, at a version no other functional
# script touches (functional-nuget.sh's own fixture is 13.0.3) — through a
# mirror of nuget.org made for the run, so the first request here is a
# genuine cold miss within one CI run.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

functional_mirror nuget https://api.nuget.org/v3/index.json
slug="$FUNCTIONAL_SLUG"
package="${KURRA_BASE_URL}/nuget/${slug}/v3-flatcontainer/newtonsoft.json/13.0.1/newtonsoft.json.13.0.1.nupkg"
before="$(usage_cache_hit_count nuget)"

echo "1. Fetching newtonsoft.json 13.0.1 - cache miss"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" "$package"
assert_cache_hit_delta nuget "$before" 0

echo "2. Fetching newtonsoft.json 13.0.1 again - cache hit"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" "$package"
assert_cache_hit_delta nuget "$before" 1

echo "Cache hit/miss conformance test complete!"
echo "#############################"
