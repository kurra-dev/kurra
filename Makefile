.PHONY: build run test test-db dev-db dev-db-down lint fmt vet

build:
	go build -o bin/cachegate ./cmd/cachegate

run:
	go run ./cmd/cachegate

test:
	go test ./...

# Starts local PostgreSQL for development (matches config.Load's default
# CACHEGATE_DATABASE_URL) and for test-db below.
dev-db:
	docker compose -f deploy/docker-compose.dev.yml up -d

dev-db-down:
	docker compose -f deploy/docker-compose.dev.yml down

# Runs the Postgres-backed integration tests against dev-db. Requires
# `make dev-db` first.
test-db:
	CACHEGATE_TEST_DATABASE_URL="postgres://cachegate:cachegate@localhost:5432/cachegate?sslmode=disable" go test ./internal/db/...

fmt:
	gofmt -l -w .

vet:
	go vet ./...

# Requires golangci-lint (https://golangci-lint.run) to be installed locally.
lint:
	golangci-lint run ./...
