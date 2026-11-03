#!/usr/bin/env bash
# Real `composer` (the official composer:2 image) installing psr/log
# through kurra's pull-through Composer repository, twice from a cold
# client cache so the second dist download is a genuine server-side
# cache hit; then a second mirror registry created through the registries
# admin API and used by the same client. Auth is composer's own http-basic
# (COMPOSER_AUTH), token as the password. Both mirrors of Packagist are made
# for the run.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

composer_auth="{\"http-basic\":{\"${KURRA_HOST}\":{\"username\":\"x\",\"password\":\"${KURRA_TOKEN}\"}}}"

# composer_install <slug> <requirement...>: a fresh project + a fresh
# composer cache every time, so nothing is served client-side.
composer_install() {
  local slug="$1" require="$2"
  real_client -e COMPOSER_ALLOW_SUPERUSER=1 -e "COMPOSER_AUTH=${composer_auth}" composer:2 sh -c "
    mkdir /p && cd /p &&
    printf '{\"repositories\":[{\"type\":\"composer\",\"url\":\"${KURRA_CLIENT_BASE_URL}/composer/${slug}\"},{\"packagist.org\":false}],\"require\":{${require}}}' > composer.json &&
    composer install --no-interaction --no-progress 2>&1 &&
    test -f vendor/psr/log/composer.json"
}

functional_mirror composer https://repo.packagist.org
first="$FUNCTIONAL_SLUG"
echo "1. composer install psr/log via a Packagist mirror (cold client cache)"
composer_install "$first" '"psr/log":"3.0.2"' >/dev/null
echo "2. again from another cold client — the dist must now come from kurra's cache"
composer_install "$first" '"psr/log":"3.0.2"' >/dev/null
assert_cache_hit composer

echo "3. admin API: a new mirror registry is immediately usable by composer, and gone after removal"
slug="$(functional_slug composer)"
registry_id="$(create_mirror composer "$slug" https://repo.packagist.org)"
on_exit_delete_registry "$registry_id"
composer_install "$slug" '"psr/log":"3.0.2"' >/dev/null

delete_registry "$registry_id"
wait_for_removal
if composer_install "$slug" '"psr/log":"3.0.2"' >/dev/null 2>&1; then
  echo "composer install unexpectedly succeeded against a removed registry" >&2
  exit 1
fi

echo "OK: real composer client installed through kurra, cache-hit on repeat, registry admin round-tripped"
