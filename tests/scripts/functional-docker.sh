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

echo "$KURRA_TOKEN" | docker login localhost:8081 -u kurra --password-stdin

docker pull localhost:8081/library/hello-world:latest # cache miss
docker rmi localhost:8081/library/hello-world:latest
docker pull localhost:8081/library/hello-world:latest # cache hit

assert_cache_hit docker

docker logout localhost:8081
