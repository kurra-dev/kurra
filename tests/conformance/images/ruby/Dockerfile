# Build context: tests/conformance/images/ruby
# The official Ruby slim image has no curl, which scenarios use to read the
# registry.
FROM ruby:3.3-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/*
