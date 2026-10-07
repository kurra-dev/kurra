#!/usr/bin/env bash
# Real `composer` requiring a package a tenant uploaded to their own hosted
# Composer registry (needs a stack whose license grants the hosted-registry
# feature: `make dev-up EDITION=enterprise`). The script creates the hosted registry for its
# run and removes it on exit. Composer has no push protocol, so the upload
# itself is kurra's admin API (curl); everything a package consumer does is
# the real client.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
stamp="$(date +%s)"
slug="functional-pub-${stamp}"
pkg="kurra/demo${stamp}"
composer_auth="{\"http-basic\":{\"localhost:8080\":{\"username\":\"x\",\"password\":\"${KURRA_TOKEN}\"}}}"
registry_id=""
work="$(mktemp -d)"
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: ${bearer}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "1. Creating a hosted Composer registry (${slug})"
registry_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"ecosystem\":\"composer\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
base="${KURRA_BASE_URL}/composer/${slug}"
upload="${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/composer-packages"

echo "2. Building and uploading ${pkg} 1.0.0 (admin API)"
printf '{"name":"%s","description":"functional test","type":"library"}' "$pkg" > "${work}/composer.json"
mkdir -p "${work}/src" && echo '<?php // demo' > "${work}/src/Demo.php"
( cd "$work" && zip -q package.zip composer.json src/Demo.php )
assert_status 201 -H "Authorization: ${bearer}" -F version=1.0.0 -F "zip=@${work}/package.zip" -X POST "$upload"

echo "3. Real composer requires ${pkg}:1.0.0 from the hosted registry"
real_client -e COMPOSER_ALLOW_SUPERUSER=1 -e "COMPOSER_AUTH=${composer_auth}" composer:2 sh -c "
  mkdir /p && cd /p &&
  printf '{\"repositories\":[{\"type\":\"composer\",\"url\":\"https://localhost:8080/composer/${slug}\"},{\"packagist.org\":false}],\"require\":{\"${pkg}\":\"1.0.0\"}}' > composer.json &&
  composer install --no-interaction --no-progress 2>&1 &&
  test -f vendor/${pkg}/src/Demo.php"

echo "4. Re-uploading the same version, in another spelling, is rejected (immutable once published)"
assert_status 409 -H "Authorization: ${bearer}" -F version=1.0.0 -F "zip=@${work}/package.zip" -X POST "$upload"
assert_status 409 -H "Authorization: ${bearer}" -F version=v1.0.0 -F "zip=@${work}/package.zip" -X POST "$upload"

echo "5. A package the registry does not have is a 404, never a fetch from Packagist"
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
assert_status 404 -H "Authorization: ${BASIC}" "${base}/p2/psr/log.json"

echo "6. A path without a registry slug is not served"
assert_status 404 -H "Authorization: ${BASIC}" "${KURRA_BASE_URL}/composer/packages.json"

assert_cache_hit composer-published
echo "OK: real composer client installed a package served from kurra's own hosted registry"
