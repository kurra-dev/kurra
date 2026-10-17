# Build context: tests/conformance/images/apt
# Debian's stable image has apt; scenarios also need curl to read the registry
# and CA certificates for the client's own trust.
FROM debian:stable-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl ca-certificates gnupg \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /work /etc/conformance /etc/apt/kurra.sources.d
