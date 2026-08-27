FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -o /out/cachegate ./cmd/cachegate

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/cachegate /cachegate
EXPOSE 8080
ENTRYPOINT ["/cachegate"]
