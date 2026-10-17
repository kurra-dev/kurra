# Build context: tests/conformance/images/python
# The official Python image has no curl, which scenarios use to read the
# registry, and no twine, which publishes to a hosted registry.
FROM python:3.12-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir twine
