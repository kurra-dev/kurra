#!/usr/bin/env bash
# Removes the registries the tenant was seeded with (the default mirrors of
# every ecosystem and anything devseed made), so the functional scripts, which
# each make and remove their own, fit the unlicensed ceiling of ten mirrors.
# Run once before them by `make test-functional`; safe to run again.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

tenant_id="$(kurra_tenant_id)"
ids="$(api "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries?limit=100" | jq -r '.data[] | select(.state == null or .state == "active") | .id')"
n=0
for id in $ids; do
  delete_registry "$id"
  n=$((n + 1))
done
echo "functional-prepare: removed ${n} seeded registries from tenant ${tenant_id}"
