# Build context: tests/conformance/images/apk
# Alpine's own image has apk; scenarios also need curl to read the registry.
FROM alpine:3
RUN apk add --no-cache curl ca-certificates \
    && mkdir -p /work /etc/conformance
