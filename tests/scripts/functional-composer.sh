#!/usr/bin/env bash
# Real `composer` (the official composer:2 image) installing psr/log
# through kurra's pull-through Composer repository, twice from a cold
# client cache so the second dist download is a genuine server-side
# cache hit; then the admin-API upstream lifecycle driven by the same
# client. Auth is composer's own http-basic (COMPOSER_AUTH), token as the
# password. Relies on cmd/devseed's pre-seeded "packagist" upstream (or
# an upstream with that slug created through the admin API).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

composer_auth="{\"http-basic\":{\"localhost:8080\":{\"username\":\"x\",\"password\":\"${KURRA_TOKEN}\"}}}"

# composer_install <slug> <requirement...>: a fresh project + a fresh
# composer cache every time, so nothing is served client-side.
composer_install() {
  local slug="$1" require="$2"
  real_client -e COMPOSER_ALLOW_SUPERUSER=1 -e "COMPOSER_AUTH=${composer_auth}" composer:2 sh -c "
    mkdir /p && cd /p &&
    printf '{\"repositories\":[{\"type\":\"composer\",\"url\":\"https://localhost:8080/composer/${slug}\"},{\"packagist.org\":false}],\"require\":{${require}}}' > composer.json &&
    composer install --no-interaction --no-progress 2>&1 &&
    test -f vendor/psr/log/composer.json"
}

echo "1. composer install psr/log via the seeded packagist upstream (cold client cache)"
composer_install packagist '"psr/log":"3.0.2"' >/dev/null
echo "2. again from another cold client — the dist must now come from kurra's cache"
composer_install packagist '"psr/log":"3.0.2"' >/dev/null
assert_cache_hit composer

echo "3. admin API: a new upstream is immediately usable by composer, and gone after delete"
tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="functional-test-$(date +%s)"
upstream_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"name\":\"Functional test upstream\",\"slug\":\"${slug}\",\"upstream_base\":\"https://repo.packagist.org\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams" | jq -r '.id')"
if [ -z "$upstream_id" ] || [ "$upstream_id" = "null" ]; then
  echo "failed to create a functional-test composer upstream" >&2
  exit 1
fi
composer_install "$slug" '"psr/log":"3.0.2"' >/dev/null

curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams/${upstream_id}"
if composer_install "$slug" '"psr/log":"3.0.2"' >/dev/null 2>&1; then
  echo "composer install unexpectedly succeeded against a deleted upstream" >&2
  exit 1
fi

echo "OK: real composer client installed through kurra, cache-hit on repeat, admin CRUD round-tripped"
