#!/usr/bin/env bash
# Scripted version of tests/npm/README.md. Real npm client against a
# running kurra (`make dev-up`); npm's own client-side caching isn't
# reliable enough to prove a *server*-side cache hit (confirmed live —
# see the README), so the second round-trip is a direct curl instead.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

cd tests/npm

echo "Cleaning node_modules and package-lock.json ..."
rm -rf node_modules package-lock.json
# NPM_CONFIG_STRICT_SSL=false: dev-up's cert is a throwaway self-signed
# one (deploy/dev-tls/), same reasoning as this suite's curl -k elsewhere
# — not set in the committed .npmrc since a real deployment's cert
# should never be exempted this way.
NPM_CONFIG_STRICT_SSL=false npm install # cache miss — fetched from registry.npmjs.org through kurra

echo "Asserting cache-hit for package left-pad @ 1.3.0"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/npm/left-pad/-/left-pad-1.3.0.tgz" # cache hit

assert_cache_hit npm

echo "NPM functional test complete!"
echo "#############################"
echo ""
cat /home/runner/.npm/_logs/*.log
