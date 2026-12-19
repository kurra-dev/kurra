# Builds the web console (web/dist-app) so the image always carries the
# real console, always served at /dashboard/ (web/embed.go's
# //go:embed), instead of dist-app's checked-in placeholder.
# Needs web's `build:app` npm script (writes web/dist-app).
FROM node:26 AS webbuild
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build:app

FROM golang:1.27-alpine AS build
RUN apk add --no-cache gcc musl-dev
WORKDIR /src
# Deps first, so a source-only change reuses the download layer; the cache
# mounts keep the module + Go build caches across builds (the GOCACHE the
# host has doesn't exist inside the builder).
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY enterprise ./enterprise
COPY docs/openapi ./docs/openapi
COPY web/embed.go ./web/embed.go
COPY --from=webbuild /src/web/dist-app ./web/dist-app
# Both empty by default — this is what makes the plain, no-args `docker
# build` path (`make dev-up`'s image, and any real production build) an
# ordinary OSS build, unchanged from before these args existed. Only the
# enterprise dev image (tests/scripts/matrix/stack.sh, tests/kindfq)
# overrides them, to `-tags enterprise devlicense` — see
# the licensing design's "Local dev enterprise stack" section and
# enterprise/internal/license/devkey.go's doc for why devlicense is safe to build
# only there and nowhere else.
ARG GO_BUILD_TAGS=""
ARG GO_LDFLAGS=""
# The main package to build; the enterprise entrypoints are under
# ./enterprise/cmd.
ARG MAIN_PKG="./cmd/kurra"
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -tags "${GO_BUILD_TAGS}" -ldflags "${GO_LDFLAGS}" -o /out/kurra "${MAIN_PKG}" && \
    CGO_ENABLED=1 go build -o /out/bootstrapreset ./cmd/bootstrapreset

# FROM gcr.io/distroless/static-debian12
FROM alpine AS runtime
# Alpine's own image tag can lag its apk repo by a point release — pull
# the latest packages (libssl3/libcrypto3 in particular) at build time
# rather than trusting whatever snapshot the base layer happened to
# freeze, so a stale base image doesn't fail grype's high/critical gate
# in ci.yml/release.yml on CVEs Alpine has already patched upstream.
RUN apk upgrade --no-cache
# kurra keeps no state on the local filesystem (all state is Postgres/
# S3-compatible storage — internal/storage has no local-disk backend); the
# only file it writes is the first-run admin token, below. It
# reads no path it doesn't already need world-readable access to
# (KURRA_TLS_CERT_FILE/KEY_FILE, KURRA_LICENSE_FILE — always bind-
# mounted read-only), and binds only unprivileged ports (:8080, and
# optionally :8443/:9090 via KURRA_REGISTRY_LISTEN_ADDR/KURRA_METRICS_ADDR) — so
# there's no reason to run as root. A fixed uid/gid (not
# --system-generated) so a Kubernetes securityContext can pin
# runAsUser/runAsGroup to the same value the image already uses,
# rather than guessing — see the Helm chart design.
RUN addgroup -g 10001 kurra && adduser -D -u 10001 -G kurra kurra
# The one-time admin token written by the first-run bootstrap (mode 0600).
# Owned by the runtime user so a fresh container can write it without a mount.
RUN mkdir -p /var/lib/kurra && chown kurra:kurra /var/lib/kurra && chmod 0700 /var/lib/kurra
ENV KURRA_BOOTSTRAP_TOKEN_FILE=/var/lib/kurra/bootstrap-admin-token
USER kurra:kurra
EXPOSE 8080
ENTRYPOINT ["/kurra"]

# The release image (.goreleaser.yaml, --target=release): GoReleaser's
# prebuilt binaries, laid out in its context as <os>/<arch>/<binary>.
FROM runtime AS release
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/kurra /kurra
COPY $TARGETPLATFORM/bootstrapreset /bootstrapreset

# The default target builds both binaries from this tree.
FROM runtime
COPY --from=build /out/kurra /kurra
# Recovery when the first-run token is lost: `/bootstrapreset`.
COPY --from=build /out/bootstrapreset /bootstrapreset
