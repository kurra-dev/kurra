FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -o /out/kurra ./cmd/kurra

FROM gcr.io/distroless/static-debian12
COPY --from=build /out/kurra /kurra
EXPOSE 8080
ENTRYPOINT ["/kurra"]
