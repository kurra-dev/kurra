#!/usr/bin/env bash
# Scripted version of tests/gomod/README.md's curl walkthrough — the part
# that exercises real auth, against a mirror of proxy.golang.org made for the
# run. The real `go` CLI refuses to send any credential to a GOPROXY whose
# certificate it does not trust (see the README for the Go-toolchain-source
# citations), so this stays curl-only.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

functional_mirror go https://proxy.golang.org
slug="$FUNCTIONAL_SLUG"
mirror="${KURRA_BASE_URL}/go/${slug}"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/list"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@latest"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/v0.9.1.zip" # cache miss

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/v0.9.1.zip" # cache hit

assert_cache_hit go
