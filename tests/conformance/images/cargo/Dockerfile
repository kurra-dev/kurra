# Build context: tests/conformance/images/cargo
# The official Rust image has no curl, which scenarios use to read the registry.
FROM rust:1-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*
