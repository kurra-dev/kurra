#!/usr/bin/env bash
# Scripted version of tests/cargo/README.md's "Publish flow" section —
# enterprise-only (entitlement.FeaturePrivateRegistry), needs
# `make dev-up-ee` running, not the OSS `make dev-up`. Verified live
# against a real dev-up-ee server; see that section for the walkthrough.
# No cargo/rustc toolchain needed — python3's struct module builds
# cargo publish's own <u32 LE length>-prefixed binary framing directly.
# Note the auth header has no `Bearer` prefix, matching cargo's own
# RFC 3139 convention (same as the mirror's own functional-cargo.sh).
#
# The crate name is timestamp-suffixed: cargo crates are immutable and
# never deleted (only yanked — there's no admin-delete for this
# ecosystem, unlike Maven/NuGet/PyPI), so a fixed name would 409 on any
# re-run against a persistent dev-db. IndexPath's 2/2-prefix scheme
# only ever looks at a name's first 4 characters, so "kurrapub" staying
# the fixed prefix keeps the derived index path predictable regardless
# of the timestamp suffix.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

name="kurrapub$(date +%s)"
index_path="${name:0:2}/${name:2:2}/${name}"
body="$(mktemp)"
trap 'rm -f "$body"' EXIT

echo "1. Building a real cargo-publish binary-framed body for ${name}"
python3 - "$body" "$name" <<'EOF'
import json, struct, sys
body_path, crate_name = sys.argv[1], sys.argv[2]
meta = json.dumps({"name": crate_name, "vers": "1.0.0", "deps": []}).encode()
crate = b"kurra publish-flow smoke test"
with open(body_path, "wb") as f:
    f.write(struct.pack("<I", len(meta)) + meta + struct.pack("<I", len(crate)) + crate)
EOF

echo "2. Publishing - cache miss equivalent (first publish)"
assert_status 200 -X PUT -H "Authorization: ${KURRA_TOKEN}" \
  --data-binary "@${body}" "${KURRA_BASE_URL}/cargo/api/v1/crates/new"

echo "3. Reading the sparse-index document back (server-built, real cksum)"
assert_status 200 -H "Authorization: ${KURRA_TOKEN}" "${KURRA_BASE_URL}/cargo/${index_path}"

echo "4. Downloading the published crate"
assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/api/v1/crates/${name}/1.0.0/download"

echo "5. Re-publishing the same version is rejected (409 - immutable once published)"
assert_status 409 -X PUT -H "Authorization: ${KURRA_TOKEN}" \
  --data-binary "@${body}" "${KURRA_BASE_URL}/cargo/api/v1/crates/new"

echo "6. Yanking - a real state transition, not an admin-API stub"
assert_status 200 -X DELETE -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/api/v1/crates/${name}/1.0.0/yank"

echo "7. Confirming the sparse-index line now reports yanked:true"
yanked="$(curl -sk -H "Authorization: ${KURRA_TOKEN}" "${KURRA_BASE_URL}/cargo/${index_path}" | jq -r '.yanked')"
if [ "$yanked" != "true" ]; then
  echo "expected yanked=true after yank, got '${yanked}'" >&2
  exit 1
fi

echo "8. Asserting usage recorded under the cargo-published ecosystem"
assert_cache_hit cargo-published

echo "Cargo publish-flow functional test complete!"
echo "#################################################"
