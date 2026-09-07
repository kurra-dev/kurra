#!/usr/bin/env bash
# Scripted version of tests/maven/README.md's curl walkthrough — the
# part actually verified against a running server (no mvn toolchain
# assumed present in CI). Maven auth is HTTP Basic, token as the password.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

basic="Basic $(printf 'x:%s' "$KURRA_TOKEN" | base64)"

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/maven/com/google/code/gson/gson/maven-metadata.xml"

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom" # cache miss

assert_status 200 -H "Authorization: ${basic}" \
  "${KURRA_BASE_URL}/maven/com/google/code/gson/gson/2.10.1/gson-2.10.1.pom" # cache hit

assert_cache_hit maven
