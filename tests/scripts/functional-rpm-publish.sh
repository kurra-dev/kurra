#!/usr/bin/env bash
# Real `dnf install` of a package a tenant published to their own
# "published"-kind RPM upstream (needs an organization license with hosted registries).
# yum/dnf has no push protocol, so the upload is kurra's admin API
# (curl); everything a package consumer does is the real client. The
# generated repodata is unsigned by design, so repo_gpgcheck=0.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
bearer="Bearer ${KURRA_TOKEN}"
slug="rpmpub-$(date +%s)"
fixture="$(pwd)/internal/rpmhosted/testdata/kurra-test-1.0.0-1.noarch.rpm"

echo "1. Creating a published rpm upstream (${slug})"
upstream_id="$(curl -sk -H "Authorization: ${bearer}" -H "Content-Type: application/json" \
  -d "{\"name\":\"Functional publish\",\"slug\":\"${slug}\",\"upstream_base\":\"https://example.invalid\",\"kind\":\"published\"}" \
  -X POST "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams" | jq -r '.id')"
[ -n "$upstream_id" ] && [ "$upstream_id" != "null" ] || { echo "failed to create upstream" >&2; exit 1; }
trap 'curl -sk -H "Authorization: ${bearer}" -X DELETE -o /dev/null "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams/${upstream_id}"' EXIT

echo "2. Uploading kurra-test-1.0.0-1.noarch.rpm (admin API)"
assert_status 201 -H "Authorization: ${bearer}" -F "rpm=@${fixture}" -X POST \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams/${upstream_id}/packages"

echo "3. Real dnf installs it from the published repo, and rpm sees it installed"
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
assert_status 409 -H "Authorization: ${bearer}" -F "rpm=@${fixture}" -X POST \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/rpm-upstreams/${upstream_id}/packages"

assert_cache_hit rpm-published
echo "OK: real dnf client installed a package served from kurra's own published upstream"
