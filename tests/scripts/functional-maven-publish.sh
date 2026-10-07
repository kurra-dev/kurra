#!/usr/bin/env bash
# Scripted version of tests/maven/README.md's "Publish flow" section: a
# release deployed to a hosted Maven registry the way `mvn deploy` does (files,
# then the artifact-level maven-metadata.xml that commits the version) and read
# back. Needs a stack whose license grants the hosted-registry feature
# (`make dev-up EDITION=enterprise`). The script creates a hosted registry for its run and
# removes it on exit. The real Maven and Gradle clients are exercised by the
# matrix (make test-clients-run E=maven).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
slug="func-maven-$$"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -f /tmp/kurra-maven-publish-test.jar
}
trap cleanup EXIT

echo "0. Creating a hosted Maven registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"maven\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
hosted="${KURRA_BASE_URL}/maven/${slug}"
dir="dev/kurra/publish-test"
path="${dir}/1.0.0/publish-test-1.0.0.jar"

echo "publish-test-bytes" >/tmp/kurra-maven-publish-test.jar

echo "1. Deploying a jar: a new version is staged, so nothing is served yet"
assert_status 201 -X PUT -H "Authorization: ${basic}" \
  --data-binary @/tmp/kurra-maven-publish-test.jar "${hosted}/${path}"
assert_status 404 -H "Authorization: ${basic}" "${hosted}/${path}"

echo "2. The artifact-level maven-metadata.xml, uploaded last as mvn and Gradle do, commits the version"
metadata='<metadata><groupId>dev.kurra</groupId><artifactId>publish-test</artifactId><versioning><versions><version>1.0.0</version></versions></versioning></metadata>'
assert_status 201 -X PUT -H "Authorization: ${basic}" -d "${metadata}" "${hosted}/${dir}/maven-metadata.xml"

echo "3. Reading the deployed jar back from the tenant's own storage"
assert_status 200 -H "Authorization: ${basic}" "${hosted}/${path}"

echo "4. maven-metadata.xml is generated from what has been deployed"
curl -sk -H "Authorization: ${basic}" "${hosted}/${dir}/maven-metadata.xml" | grep -q '<version>1.0.0</version>' \
  || { echo "the generated metadata does not list 1.0.0" >&2; exit 1; }

echo "5. Re-deploying the same bytes succeeds, different bytes are rejected (409: immutable once published)"
assert_status 201 -X PUT -H "Authorization: ${basic}" \
  --data-binary @/tmp/kurra-maven-publish-test.jar "${hosted}/${path}"
assert_status 409 -X PUT -H "Authorization: ${basic}" --data-binary "different" "${hosted}/${path}"

echo "6. A package the registry does not have is a miss, never a fetch from Maven Central"
assert_status 404 -H "Authorization: ${basic}" "${hosted}/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom"

echo "7. Removing a version through the admin API (mvn deploy's own protocol has no delete)"
assert_status 204 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/maven-packages/dev.kurra/publish-test/1.0.0"
assert_status 404 -H "Authorization: ${basic}" "${hosted}/${path}"

echo "8. Asserting usage recorded under the maven-published ecosystem"
assert_cache_hit maven-published

echo "Maven publish-flow functional test complete!"
echo "#################################################"
