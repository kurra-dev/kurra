#!/usr/bin/env bash
# Scripted version of tests/gomod/README.md's curl walkthrough — the
# part that exercises real auth. The real `go` CLI can't be scripted
# against kurra's plain-HTTP dev listener at all (it refuses to send any
# credential — bearer, Basic, or netrc — to a non-HTTPS GOPROXY; see the
# README for the confirmed Go-toolchain-source citations), so this
# stays curl-only.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

# The seeded mirror of proxy.golang.org is the registry "go-proxy".
mirror="${KURRA_BASE_URL}/go/go-proxy"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/list"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@latest"

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/v0.9.1.zip" # cache miss

assert_status 200 -H "Authorization: Bearer ${KURRA_TOKEN}" \
  "${mirror}/github.com/pkg/errors/@v/v0.9.1.zip" # cache hit

assert_cache_hit go
