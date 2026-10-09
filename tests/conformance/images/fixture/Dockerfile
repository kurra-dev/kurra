# Build context: tests/conformance
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/fixture ./cmd/fixture
COPY internal ./internal
RUN CGO_ENABLED=0 go build -o /fixture ./cmd/fixture

FROM alpine:3.22
COPY --from=build /fixture /usr/local/bin/fixture
EXPOSE 8080
ENTRYPOINT ["fixture"]
