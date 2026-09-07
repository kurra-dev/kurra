#!/usr/bin/env bash
# Scripted version of tests/docker/README.md's "Local dev stack" path —
# real `docker` client against the throwaway local registry `make
# dev-up` already seeds (devseed's "local-dev-registry" upstream), so
# this has no external Docker Hub dependency or rate limit to worry
# about. `docker rmi` between pulls forces a real second round-trip to
# kurra — docker's own local image store would otherwise skip the
# network on a repeat pull of an already-present digest.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
source tests/scripts/lib.sh

echo "1. Authenticating with Kurra OCI registry"
echo "$KURRA_TOKEN" | docker login localhost:8081 -u kurra --password-stdin

echo "2. Pulling hello-world:latest - cache miss"
docker pull localhost:8081/library/hello-world:latest # cache miss

echo "3. Removing hello-world:latest from docker daemon"
docker rmi localhost:8081/library/hello-world:latest

echo "4. Pulling hello-world:latest - cache hit"
docker pull localhost:8081/library/hello-world:latest # cache hit

echo "5. Asserting cache hit"
assert_cache_hit docker

echo "6. docker logout"
docker logout localhost:8081
