# Build context: tests/conformance/images/terraform
# The official Terraform image has only wget; scenarios use curl to read the
# registry. The platform is fixed so the provider zips a scenario fetches are
# the ones the fixture publishes.
FROM --platform=linux/amd64 hashicorp/terraform:1.16
RUN apk add --no-cache curl && mkdir -p /work
