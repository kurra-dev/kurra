#!/usr/bin/env bash
# Scripted version of tests/cargo/README.md's curl walkthrough — the
# part actually verified against a running server (no cargo/rustc
# toolchain assumed present in CI). Note the auth header has no `Bearer`
# prefix here, unlike npm/NuGet/Go — cargo's own RFC 3139 convention.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/config.json"

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/li/bc/libc"

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/api/v1/crates/libc/0.2.169/download" # cache miss

assert_status 200 -H "Authorization: ${KURRA_TOKEN}" \
  "${KURRA_BASE_URL}/cargo/api/v1/crates/libc/0.2.169/download" # cache hit

assert_cache_hit cargo
