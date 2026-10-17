# Build context: tests/conformance/images/php
# The official Composer image has no curl binary, which scenarios use to read
# the registry.
FROM composer:2
RUN apk add --no-cache curl && mkdir -p /work
