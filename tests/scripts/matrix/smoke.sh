#!/usr/bin/env bash
# Harness self-check: the namespace holder forwards to the dev stack, the
# dev-tls cert validates from inside a client container, the throwaway
# token authenticates, and cleanup leaves nothing behind.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../../.."
source tests/scripts/matrix/lib.sh

mx_pull curlimages/curl:latest
mx_init

curl_in() {
  mx_client curl curlimages/curl:latest curl -s --cacert /kurra-cert.pem "$@"
}

mx_check "https://localhost:8080 validates the dev cert from a client container" \
  curl_in -o /dev/null --fail -w '%{http_code}' "${MX_BASE}/healthz"
mx_check "throwaway token is accepted (Bearer, /me)" \
  curl_in -o /dev/null --fail -H "Authorization: Bearer ${MX_TOKEN}" "${MX_BASE}/api/v1/me"
mx_check "no credentials is rejected with 401" bash -c \
  "[ \"\$(curl -sk -o /dev/null -w '%{http_code}' ${MX_BASE}/api/v1/me)\" = 401 ]"

mx_finish
