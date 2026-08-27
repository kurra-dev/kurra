.PHONY: build run test lint fmt vet

build:
	go build -o bin/cachegate ./cmd/cachegate

run:
	go run ./cmd/cachegate

test:
	go test ./...

fmt:
	gofmt -l -w .

vet:
	go vet ./...

# Requires golangci-lint (https://golangci-lint.run) to be installed locally.
lint:
	golangci-lint run ./...
