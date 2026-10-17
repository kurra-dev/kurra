# Build context: tests/conformance/images/dnf
# Fedora's own image has dnf and curl; this clears its default repositories so
# only the registry under test is used, and makes the working directory.
FROM fedora:latest
RUN rm -f /etc/yum.repos.d/*.repo && mkdir -p /work /etc/conformance
