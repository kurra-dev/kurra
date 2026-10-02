#!/usr/bin/env bash
# Scripted version of tests/pypi/README.md. Real pip client — token goes
# in the index URL as the HTTP Basic password (pip has no native bearer
# support for a custom index). --trusted-host skips TLS verification for
# dev-up's self-signed cert, the pip equivalent of this suite's curl -k.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

proto="${KURRA_BASE_URL%%://*}"
hostport="${KURRA_BASE_URL#*://}"

cd tests/pypi
echo "1. Configuring venv and pip index url"
python3 -m venv venv
# "pypi" is the slug of the tenant's default PyPI mirror registry.
export PIP_INDEX_URL="${proto}://x:${KURRA_TOKEN}@${hostport}/pypi/pypi/simple/"

echo "2. Installing requirements via pip - cache miss"
venv/bin/pip install --no-cache-dir --trusted-host "${hostport%%:*}" -r requirements.txt # cache miss

echo "3. Installing requirements via pip - cache hit"
venv/bin/pip install --no-cache-dir --force-reinstall --trusted-host "${hostport%%:*}" -r requirements.txt # cache hit — real second round-trip

echo "4. Asserting cache hit"
assert_cache_hit pypi
