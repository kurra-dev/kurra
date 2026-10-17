# Build context: tests/conformance/images/php
# The official Composer image has no curl binary, which scenarios use to read
# the registry and to upload a package to it, and no zip to make one with.
FROM composer:2
RUN apk add --no-cache curl zip && mkdir -p /work
