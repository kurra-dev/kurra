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
RUN CGO_ENABLED=1 go build -o /out/kurra ./cmd/kurra

# FROM gcr.io/distroless/static-debian12
FROM alpine
COPY --from=build /out/kurra /kurra
EXPOSE 8080
ENTRYPOINT ["/kurra"]
