#!/usr/bin/env bash
# Real `composer` requiring a package a tenant published to their own
# "published"-kind Composer upstream (enterprise: needs `make dev-up-ee`).
# Composer has no push protocol, so the upload itself is kurra's admin
# API (curl); everything a package consumer does is the real client.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
stamp="$(date +%s)"
slug="functional-pub-${stamp}"
pkg="kurra/demo${stamp}"
composer_auth="{\"http-basic\":{\"localhost:8080\":{\"username\":\"x\",\"password\":\"${KURRA_TOKEN}\"}}}"

echo "1. Creating a published-kind Composer upstream (${slug})"
upstream_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"name\":\"Functional publish\",\"slug\":\"${slug}\",\"upstream_base\":\"https://example.invalid\",\"kind\":\"published\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams" | jq -r '.id')"
[ -n "$upstream_id" ] && [ "$upstream_id" != "null" ] || { echo "failed to create upstream" >&2; exit 1; }
trap 'curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams/${upstream_id}"' EXIT

echo "2. Building and uploading ${pkg} 1.0.0 (admin API)"
work="$(mktemp -d)"
printf '{"name":"%s","description":"functional test","type":"library"}' "$pkg" > "${work}/composer.json"
mkdir -p "${work}/src" && echo '<?php // demo' > "${work}/src/Demo.php"
( cd "$work" && python3 -c "
import zipfile
z = zipfile.ZipFile('package.zip', 'w')
z.write('composer.json'); z.write('src/Demo.php')
z.close()" )
assert_status 201 -H "Authorization: ${bearer}" -F version=1.0.0 -F "zip=@${work}/package.zip" -X POST \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams/${upstream_id}/packages"

echo "3. Real composer requires ${pkg}:1.0.0 from the published upstream"
real_client -e COMPOSER_ALLOW_SUPERUSER=1 -e "COMPOSER_AUTH=${composer_auth}" composer:2 sh -c "
  mkdir /p && cd /p &&
  printf '{\"repositories\":[{\"type\":\"composer\",\"url\":\"https://localhost:8080/composer/${slug}\"},{\"packagist.org\":false}],\"require\":{\"${pkg}\":\"1.0.0\"}}' > composer.json &&
  composer install --no-interaction --no-progress 2>&1 &&
  test -f vendor/${pkg}/src/Demo.php"

echo "4. Re-uploading the same version is rejected (immutable once published)"
assert_status 409 -H "Authorization: ${bearer}" -F version=1.0.0 -F "zip=@${work}/package.zip" -X POST \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/composer-upstreams/${upstream_id}/packages"

assert_cache_hit composer-published
echo "OK: real composer client installed a package served from kurra's own published upstream"
