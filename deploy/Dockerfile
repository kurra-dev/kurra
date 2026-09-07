# Builds web/dist so it's always embedded (web/embed.go's //go:embed) —
# whether it's actually served is still KURRA_WEB_UI_ENABLED-gated at
# runtime, so this doesn't change the "ships dark by default" posture,
# it just means the image always carries a real console instead of
# web/dist's checked-in placeholder.
FROM node:20 AS webbuild
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
RUN apk add --no-cache gcc musl-dev
WORKDIR /src
COPY go.mod ./
COPY . .
COPY --from=webbuild /src/web/dist ./web/dist
# Both empty by default — this is what makes the plain, no-args `docker
# build`/`docker compose build kurra` path (deploy/docker-compose.dev.yml's
# "kurra" service, and any real production build) an ordinary OSS build,
# unchanged from before these args existed. Only
# docker-compose.dev.yml's "kurra-ee" service (`make dev-up-ee`)
# overrides them, to `-tags enterprise devlicense` — see
# the licensing design's "Local dev enterprise stack" section and
# enterprise/license/devkey.go's doc for why devlicense is safe to build
# only there and nowhere else.
ARG GO_BUILD_TAGS=""
ARG GO_LDFLAGS=""
RUN CGO_ENABLED=1 go build -tags "${GO_BUILD_TAGS}" -ldflags "${GO_LDFLAGS}" -o /out/kurra ./cmd/kurra

# FROM gcr.io/distroless/static-debian12
FROM alpine
# Alpine's own image tag can lag its apk repo by a point release — pull
# the latest packages (libssl3/libcrypto3 in particular) at build time
# rather than trusting whatever snapshot the base layer happened to
# freeze, so a stale base image doesn't fail grype's high/critical gate
# in ci.yml/release.yml on CVEs Alpine has already patched upstream.
RUN apk upgrade --no-cache
COPY --from=build /out/kurra /kurra
EXPOSE 8080
ENTRYPOINT ["/kurra"]
