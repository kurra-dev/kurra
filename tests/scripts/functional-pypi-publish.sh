#!/usr/bin/env bash
# Scripted version of tests/pypi/README.md's "Publish flow" section —
# needs a stack whose license grants the hosted-registry feature
# (`make dev-up EDITION=enterprise`, which mints a fully-featured local dev license), not
# the plain `make dev-up`. curl -F builds the same multipart shape twine's
# Warehouse legacy upload API sends — no twine install needed.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
work="$(mktemp -d)"
slug="func-pypi-$$"
registry_id=""
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -rf "$work"
}
trap cleanup EXIT

echo "0. Creating a hosted PyPI registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"pypi\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
base="${KURRA_BASE_URL}/pypi/${slug}"

# The served filename is whatever curl's -F sends as the form file's own
# filename (the upload's declared filename, not a server-chosen one) —
# name the local file to match what step 3 requests back, same reasoning
# every other script's temp-file naming here already follows.
echo "kurra publish-flow smoke test" >"$work/publish-test-1.0.0.tar.gz"
echo "a different file under the same name" >"$work/other.tar.gz"
sha="$(sha256_hex <"$work/publish-test-1.0.0.tar.gz")"
other_sha="$(sha256_hex <"$work/other.tar.gz")"

upload() { # FILE FILENAME SHA256 -> HTTP status
  curl -sk -o /dev/null -w '%{http_code}' -X POST -u "x:${KURRA_TOKEN}" \
    -F ":action=file_upload" -F "protocol_version=1" \
    -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" -F "pyversion=source" \
    -F "sha256_digest=$3" -F "content=@$1;filename=$2" "${base}/legacy/"
}
expect() { # EXPECTED ACTUAL LABEL
  [ "$1" = "$2" ] || { echo "$3: got $2, want $1" >&2; exit 1; }
}

echo "1. Uploading the sdist"
expect 200 "$(upload "$work/publish-test-1.0.0.tar.gz" publish-test-1.0.0.tar.gz "$sha")" "first upload"

echo "2. Reading the simple-index document back (PEP 503-normalized lookup)"
assert_status 200 -H "Authorization: ${basic}" "${base}/simple/Publish-Test/"

echo "3. Reading the uploaded file back"
assert_status 200 -H "Authorization: ${basic}" "${base}/files/publish-test/publish-test-1.0.0.tar.gz"

echo "4. Uploading the same file again is a no-op (200)"
expect 200 "$(upload "$work/publish-test-1.0.0.tar.gz" publish-test-1.0.0.tar.gz "$sha")" "identical re-upload"

echo "5. Different bytes under the same filename are rejected (400)"
expect 400 "$(upload "$work/other.tar.gz" publish-test-1.0.0.tar.gz "$other_sha")" "different bytes"
assert_status 200 -H "Authorization: ${basic}" "${base}/files/publish-test/publish-test-1.0.0.tar.gz"

echo "6. A wrong digest is rejected (400)"
expect 400 "$(upload "$work/other.tar.gz" publish-test-1.0.1.tar.gz "$sha")" "wrong digest"

echo "7. A project the registry does not have is a 404, never a fetch from pypi.org"
assert_status 404 -H "Authorization: ${basic}" "${base}/simple/requests/"

echo "8. Removing via the admin API (twine upload's own protocol has no delete)"
assert_status 204 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}/pypi-packages/publish-test/1.0.0"
assert_status 404 -H "Authorization: ${basic}" "${base}/files/publish-test/publish-test-1.0.0.tar.gz"

echo "9. Asserting usage recorded under the pypi-published ecosystem"
assert_cache_hit pypi-published

echo "PyPI publish-flow functional test complete!"
echo "#################################################"
