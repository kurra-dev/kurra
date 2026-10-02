#!/usr/bin/env bash
# Harness self-check: the namespace holder forwards to the stack, the
# dev-tls cert validates from inside a client container, the throwaway
# token authenticates, and cleanup leaves nothing behind.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

mx_init

mx_check "https://localhost:8080 validates the dev cert from a client container" \
  mx_curl -o /dev/null --fail "${MX_BASE}/healthz"
mx_check "throwaway token is accepted (Bearer, /me)" \
  mx_curl -o /dev/null --fail -H "Authorization: Bearer ${MX_TOKEN}" "${MX_BASE}/api/v1/me"
mx_check "no credentials is rejected with 401" \
  mx_status 401 "${MX_BASE}/api/v1/me"

mx_finish
