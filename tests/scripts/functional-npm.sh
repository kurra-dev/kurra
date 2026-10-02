#!/usr/bin/env bash
# Scripted version of tests/npm/README.md. Real npm client against a
# running kurra (`make dev-up`); npm's own client-side caching isn't
# reliable enough to prove a *server*-side cache hit (confirmed live —
# see the README), so the second round-trip is a direct curl instead.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

cd tests/npm

# npm writes its debug log under $npm_config_cache's sibling _logs dir
# (default ~/.npm/_logs) whether the run succeeds or fails; dump it on
# every exit path — including a `set -e` bailout from npm install
# itself — not just after a clean run, or CI loses the one artifact
# npm's own error message points at.
dump_npm_debug_log() {
  local log_dir="${npm_config_cache:-$HOME/.npm}/_logs"
  shopt -s nullglob
  local logs=("$log_dir"/*.log)
  shopt -u nullglob
  if [ "${#logs[@]}" -eq 0 ]; then
    echo "no npm debug logs found in ${log_dir}"
    return
  fi
  echo "npm debug log(s) from ${log_dir}:"
  cat "${logs[@]}"
}
trap dump_npm_debug_log EXIT

echo "1. Cleaning node_modules and package-lock.json ..."
rm -rf node_modules package-lock.json
# NPM_CONFIG_STRICT_SSL=false: dev-up's cert is a throwaway self-signed
# one (deploy/dev-tls/), same reasoning as this suite's curl -k elsewhere
# — not set in the committed .npmrc since a real deployment's cert
# should never be exempted this way.
echo "2. Installing NPM packages - cache miss"
NPM_CONFIG_STRICT_SSL=false npm install # cache miss — fetched from registry.npmjs.org through kurra

echo "3. Asserting cache hit via Kurra"
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/npm/npmjs/left-pad/-/left-pad-1.3.0.tgz" # cache hit

assert_cache_hit npm

echo "NPM functional test complete!"
echo "#############################"
