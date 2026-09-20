#!/usr/bin/env bash
# Scripted version of tests/maven/README.md's "Publish flow" section —
# enterprise-only (entitlement.FeaturePrivateRegistry), needs
# `make dev-up-ee` running, not the OSS `make dev-up`. Verified live
# against a real dev-up-ee server; see that section for the walkthrough.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
path="maven/dev/kurra/publish-test/1.0.0/publish-test-1.0.0.jar"

echo "test payload" >/tmp/kurra-maven-publish-test.jar

echo "1. Deploying a jar - cache miss equivalent (first publish)"
assert_status 201 -X PUT -H "Authorization: ${basic}" \
  --data-binary @/tmp/kurra-maven-publish-test.jar "${KURRA_BASE_URL}/${path}"

echo "2. Reading the deployed jar back from the tenant's own storage"
assert_status 200 -H "Authorization: ${basic}" "${KURRA_BASE_URL}/${path}"

echo "3. Re-deploying the same path is rejected (409 - immutable once published)"
assert_status 409 -X PUT -H "Authorization: ${basic}" \
  --data-binary @/tmp/kurra-maven-publish-test.jar "${KURRA_BASE_URL}/${path}"

echo "4. Deleting via the admin API (mvn deploy's own protocol has no delete)"
assert_status 204 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/maven-packages/dev.kurra/publish-test/1.0.0"

echo "5. Asserting usage recorded under the maven-published ecosystem"
assert_cache_hit maven-published

echo "Maven publish-flow functional test complete!"
echo "#################################################"
