# The fake upstream and load generator image. kindfq.sh cross-compiles
# kfq-agent on the host and builds this with the binary's directory as the
# context, so the repository's .dockerignore (which drops tests/) is not in
# the way.
FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY kfq-agent /kfq-agent
USER 65534:65534
ENTRYPOINT ["/kfq-agent"]
