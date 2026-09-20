#!/usr/bin/env bash
# Scripted version of tests/pypi/README.md's "Publish flow" section —
# enterprise-only (entitlement.FeaturePrivateRegistry), needs
# `make dev-up-ee` running, not the OSS `make dev-up`. Verified live
# against a real dev-up-ee server; see that section for the walkthrough.
# curl -F builds the same multipart shape twine's Warehouse legacy
# upload API sends — no twine install needed.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"
tenant_id="$(kurra_tenant_id)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The served filename is whatever curl's -F sends as the form file's own
# filename (the upload's declared filename, not a server-chosen one) —
# name the local file to match what step 3 requests back, same reasoning
# every other script's temp-file naming here already follows.
echo "kurra publish-flow smoke test" >"$work/publish-test-1.0.0.tar.gz"

echo "1. Uploading - cache miss equivalent (first upload)"
assert_status 200 -X POST -u "x:${KURRA_TOKEN}" \
  -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" \
  -F "content=@${work}/publish-test-1.0.0.tar.gz" \
  "${KURRA_BASE_URL}/pypi/legacy/"

echo "2. Reading the simple-index document back (PEP 503-normalized lookup)"
assert_status 200 -H "Authorization: ${basic}" "${KURRA_BASE_URL}/pypi/simple/Publish-Test/"

echo "3. Reading the uploaded file back"
assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/pypi/files/publish-test/publish-test-1.0.0.tar.gz"

echo "4. Re-uploading the same filename is rejected (409 - immutable once uploaded)"
assert_status 409 -X POST -u "x:${KURRA_TOKEN}" \
  -F "name=publish-test" -F "version=1.0.0" -F "filetype=sdist" \
  -F "content=@${work}/publish-test-1.0.0.tar.gz" \
  "${KURRA_BASE_URL}/pypi/legacy/"

echo "5. Deleting via the admin API (twine upload's own protocol has no delete)"
assert_status 204 -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/pypi-packages/publish-test/1.0.0"

echo "6. Asserting usage recorded under the pypi-published ecosystem"
assert_cache_hit pypi-published

echo "PyPI publish-flow functional test complete!"
echo "#################################################"
