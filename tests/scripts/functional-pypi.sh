#!/usr/bin/env bash
# Scripted version of tests/pypi/README.md. Real pip client against a mirror
# of pypi.org made for the run — the token goes in the index URL as the HTTP
# Basic password (pip has no native bearer support for a custom index).
# --trusted-host skips TLS verification for the stack's self-signed cert.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

functional_mirror pypi https://pypi.org
slug="$FUNCTIONAL_SLUG"
proto="${KURRA_BASE_URL%%://*}"

cd tests/pypi
echo "1. Configuring venv and pip index url"
# A fresh venv: a kept one already has the packages, and pip then downloads
# nothing on the first install.
rm -rf venv
python3 -m venv venv
export PIP_INDEX_URL="${proto}://x:${KURRA_TOKEN}@${KURRA_HOSTPORT}/pypi/${slug}/simple/"

echo "2. Installing requirements via pip - cache miss"
venv/bin/pip install --no-cache-dir --trusted-host "${KURRA_HOST}" -r requirements.txt # cache miss

echo "3. Installing requirements via pip - cache hit"
venv/bin/pip install --no-cache-dir --force-reinstall --trusted-host "${KURRA_HOST}" -r requirements.txt # cache hit — real second round-trip

echo "4. Asserting cache hit"
assert_cache_hit pypi
