# Build context: tests/conformance/images/go
# The official Go image already has curl. This adds zip, which scenarios make
# a module's source archive with before uploading it, and the working
# directory the adapter's commands run in.
FROM golang:1.27
RUN apt-get update && apt-get install -y --no-install-recommends zip \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /work
