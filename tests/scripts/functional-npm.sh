#!/usr/bin/env bash
# Scripted version of tests/npm/README.md. Real npm client against a
# running kurra (`make dev-up`) through a mirror of registry.npmjs.org made
# for the run; npm's own client-side caching isn't reliable enough to prove
# a *server*-side cache hit (confirmed live — see the README), so the second
# round-trip is a direct curl instead.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

functional_mirror npm https://registry.npmjs.org
slug="$FUNCTIONAL_SLUG"
registry="${KURRA_BASE_URL}/npm/${slug}/"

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
trap 'dump_npm_debug_log; _functional_cleanup' EXIT

echo "1. Cleaning node_modules and package-lock.json ..."
rm -rf node_modules package-lock.json
# The registry and its token go in as environment, which outranks the
# committed .npmrc (that one names the default mirror, for the README's
# walkthrough). The stack's certificate is self-signed: trusted through
# NODE_EXTRA_CA_CERTS when it is there, verification skipped otherwise.
echo "2. Installing NPM packages - cache miss"
if [ -s "$KURRA_CA_FILE" ]; then tls=(NODE_EXTRA_CA_CERTS="$KURRA_CA_FILE"); else tls=(NPM_CONFIG_STRICT_SSL=false); fi
env "${tls[@]}" NPM_CONFIG_REGISTRY="$registry" \
  "npm_config_//${KURRA_HOSTPORT}/npm/${slug}/:_authToken=${KURRA_TOKEN}" \
  npm install # cache miss — fetched from registry.npmjs.org through kurra

echo "3. Asserting cache hit via Kurra"
# A tarball the install above fetched, so this is a hit on a fresh tenant.
assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${registry}morgan/-/morgan-1.11.0.tgz" # cache hit

assert_cache_hit npm

echo "NPM functional test complete!"
echo "#############################"
