#!/usr/bin/env bash
# Scripted version of tests/cargo/README.md's "Publish flow" section —
# needs a stack whose license grants the hosted-registry feature
# (`make dev-up EDITION=enterprise`, which mints a fully-featured local dev license), not
# the plain `make dev-up`. No cargo/rustc toolchain needed — python3's
# struct module builds cargo publish's own <u32 LE length>-prefixed binary
# framing directly. Note the auth header has no `Bearer` prefix, matching
# cargo's own RFC 3139 convention (same as the mirror's own
# functional-cargo.sh).
#
# The script creates a hosted Cargo registry for its run and removes it on
# exit. The crate name is timestamp-suffixed so a re-run never meets a
# previous run's crate. IndexPath's 2/2-prefix scheme only ever looks at a
# name's first 4 characters, so "kurrapub" staying the fixed prefix keeps the
# derived index path predictable regardless of the timestamp suffix.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

name="kurrapub$(date +%s)"
index_path="${name:0:2}/${name:2:2}/${name}"
tenant_id="$(kurra_tenant_id)"
slug="func-cargo-$$"
registry_id=""
body="$(mktemp)"
cleanup() {
  [ -n "$registry_id" ] && curl -sk -o /dev/null -X DELETE -H "Authorization: Bearer ${KURRA_TOKEN}" \
    "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries/${registry_id}" || true
  rm -f "$body"
}
trap cleanup EXIT

echo "0. Creating a hosted Cargo registry (${slug})"
registry_id="$(curl -sk -X POST -H "Authorization: Bearer ${KURRA_TOKEN}" -H 'Content-Type: application/json' \
  -d "{\"ecosystem\":\"cargo\",\"kind\":\"hosted\",\"slug\":\"${slug}\"}" \
  "${KURRA_BASE_URL}/api/v1/tenants/${tenant_id}/registries" | jq -r '.id // empty')"
[ -n "$registry_id" ] || { echo "could not create the hosted registry (needs make dev-up EDITION=enterprise)" >&2; exit 1; }
base="${KURRA_BASE_URL}/cargo/${slug}"

echo "1. Building a real cargo-publish binary-framed body for ${name}"
python3 - "$body" "$name" <<'EOF'
import json, struct, sys
body_path, crate_name = sys.argv[1], sys.argv[2]
meta = json.dumps({"name": crate_name, "vers": "1.0.0", "deps": []}).encode()
crate = b"kurra publish-flow smoke test"
with open(body_path, "wb") as f:
    f.write(struct.pack("<I", len(meta)) + meta + struct.pack("<I", len(crate)) + crate)
EOF

echo "2. Reading the generated config.json"
assert_status 200 -H "Authorization: ${KURRA_TOKEN}" "${base}/config.json"

echo "3. Publishing"
assert_status 200 -X PUT -H "Authorization: ${KURRA_TOKEN}" \
  --data-binary "@${body}" "${base}/api/v1/crates/new"

echo "4. Reading the sparse-index document back (built from the rows, real cksum)"
assert_status 200 -H "Authorization: ${KURRA_TOKEN}" "${base}/${index_path}"

echo "5. Downloading the published crate"
assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${base}/api/v1/crates/${name}/1.0.0/download"

echo "6. Re-publishing the same version is rejected (409 - immutable once published)"
assert_status 409 -X PUT -H "Authorization: ${KURRA_TOKEN}" \
  --data-binary "@${body}" "${base}/api/v1/crates/new"

echo "7. A crate the registry does not have is a 404, never a fetch from crates.io"
assert_status 404 -H "Authorization: ${KURRA_TOKEN}" "${base}/se/rd/serde"

echo "8. Yanking - a real state transition, not an admin-API stub"
assert_status 200 -X DELETE -H "Authorization: ${KURRA_TOKEN}" \
  "${base}/api/v1/crates/${name}/1.0.0/yank"

echo "9. Confirming the sparse-index line now reports yanked:true"
yanked="$(curl -sk -H "Authorization: ${KURRA_TOKEN}" "${base}/${index_path}" | jq -r '.yanked')"
if [ "$yanked" != "true" ]; then
  echo "expected yanked=true after yank, got '${yanked}'" >&2
  exit 1
fi

echo "10. Asserting usage recorded under the cargo-published ecosystem"
assert_cache_hit cargo-published

echo "Cargo publish-flow functional test complete!"
echo "#################################################"
