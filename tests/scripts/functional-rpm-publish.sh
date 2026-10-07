#!/usr/bin/env bash
# Real `dnf install` of a package a tenant uploaded to their own hosted RPM
# registry (needs a stack whose license grants the hosted-registry feature:
# `make dev-up EDITION=enterprise`). The script creates the hosted registry for its run and
# removes it on exit. yum/dnf has no push protocol, so the upload is kurra's
# admin API (curl); everything a package consumer does is the real client.
# The registry has no tenant signing, so its repodata is unsigned and
# repo_gpgcheck=0.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="rpmpub-$(date +%s)"
fixture="$(pwd)/internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: ${bearer}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
}
trap cleanup EXIT

echo "1. Creating a hosted rpm registry (${slug})"
registry_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"ecosystem\":\"rpm\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
upload="${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/rpm-packages"

echo "2. Uploading kurra-test-1.0.0-1.noarch.rpm (admin API)"
assert_status 201 -H "Authorization: ${bearer}" -F "rpm=@${fixture}" -X POST "$upload"

echo "3. Real dnf installs it from the hosted repo, and rpm sees it installed"
real_client -v "${fixture}:/fixture.rpm:ro" fedora:latest bash -c "
  cat > /etc/yum.repos.d/kurra.repo <<REPO
[kurra]
name=kurra
baseurl=https://x:${KURRA_TOKEN}@localhost:8080/rpm/${slug}/
sslcacert=/kurra-cert.pem
gpgcheck=0
repo_gpgcheck=0
REPO
  dnf --disablerepo='*' --enablerepo=kurra install -y kurra-test &&
  rpm -q kurra-test | grep -x 'kurra-test-1.0.0-1.noarch' &&
  # dnf verified the downloaded package's checksum against our primary.xml;
  # also confirm the installed package is byte-for-byte what was uploaded.
  dnf --disablerepo='*' --enablerepo=kurra download --destdir /dl kurra-test &&
  [ \"\$(sha256sum < /dl/kurra-test-1.0.0-1.noarch.rpm)\" = \"\$(sha256sum < /fixture.rpm)\" ]"

echo "4. Re-uploading the same NEVRA is rejected (immutable once published)"
assert_status 409 -H "Authorization: ${bearer}" -F "rpm=@${fixture}" -X POST "$upload"

echo "5. A package the registry does not have is a 404, never a fetch from another repository"
BASIC="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
assert_status 404 -H "Authorization: ${BASIC}" "${KURRA_BASE_URL}/rpm/${slug}/Packages/nope-1.0-1.noarch.rpm"

echo "6. A path without a registry slug is not served"
assert_status 404 -H "Authorization: ${BASIC}" "${KURRA_BASE_URL}/rpm/repodata/repomd.xml"

assert_cache_hit rpm-published
echo "OK: real dnf client installed a package served from kurra's own hosted registry"
