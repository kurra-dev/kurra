#!/usr/bin/env bash
# Scripted version of tests/cargo/README.md's curl walkthrough, plus (if
# a real cargo/rustc toolchain is on PATH) the real-client section below
# it — see that README for the 2026-09-23 verification this codifies. Both
# run against a mirror of crates.io made for the run.
# Note the auth header has no `Bearer` prefix here, unlike npm/NuGet/Go —
# cargo's own RFC 3139 convention.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

# Every Cargo URL carries a registry slug.
functional_mirror cargo https://index.crates.io
slug="$FUNCTIONAL_SLUG"
cargo_base="${KURRA_BASE_URL}/cargo/${slug}"

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${cargo_base}/config.json"

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${cargo_base}/li/bc/libc"

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${cargo_base}/api/v1/crates/libc/0.2.169/download" # cache miss

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${cargo_base}/api/v1/crates/libc/0.2.169/download" # cache hit

assert_cache_hit cargo

if ! command -v cargo >/dev/null 2>&1 || ! command -v rustc >/dev/null 2>&1; then
  echo "cargo/rustc not on PATH — skipping the real-client section (curl coverage above still ran)"
  exit 0
fi

echo "Real cargo client: cargo add + cargo build against kurra ..."

# An isolated project dir *and* CARGO_HOME — never touch the invoking
# user/CI runner's real ~/.cargo (credentials for other registries may
# live there). credential-provider is required by cargo 1.74+ for any
# authenticated registry (see the README's "one real client-side
# wrinkle") — without it cargo refuses to use the registry at all,
# regardless of what kurra sends back.
cargo_project_dir="$(mktemp -d)"
cargo_home_dir="$(mktemp -d)"
trap 'rm -rf "${cargo_project_dir}" "${cargo_home_dir}"; _functional_cleanup' EXIT

mkdir -p "${cargo_project_dir}/.cargo"
cat >"${cargo_project_dir}/.cargo/config.toml" <<EOF
[registries]
kurra = { index = "sparse+${cargo_base}/", credential-provider = "cargo:token" }
EOF
mkdir -p "${cargo_home_dir}"
cat >"${cargo_home_dir}/credentials.toml" <<EOF
[registries.kurra]
token = "${KURRA_TOKEN}"
EOF

export CARGO_HOME="${cargo_home_dir}"
# The stack's certificate is self-signed.
[ -s "$KURRA_CA_FILE" ] && export CARGO_HTTP_CAINFO="$KURRA_CA_FILE"
cd "${cargo_project_dir}"
cargo init --name kurra_cargo_functional_test --quiet
cargo add libc --registry kurra --quiet
cargo build --quiet

before="$(usage_cache_hit_count cargo)"
# Clear cargo's own local package cache (not just target/) so this
# second build re-fetches from kurra instead of being satisfied by
# cargo's own client-side cache — the whole point is proving a *server*-
# side cache hit, same distinction npm's functional test's own comment
# already makes for the identical reason.
rm -rf target "${cargo_home_dir}/registry/cache" "${cargo_home_dir}/registry/src"
cargo build --quiet
assert_cache_hit_delta cargo "${before}" 1

echo "OK: real cargo client completed init/add/build, second build was a genuine server-side cache hit"
