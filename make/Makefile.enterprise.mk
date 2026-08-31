##@ Enterprise

.PHONY: submodule-init
submodule-init: ## Clone/init the private enterprise/ submodule (requires access to kurra-dev/kurra-enterprise)
	git submodule update --init --recursive enterprise

.PHONY: submodule-update
submodule-update: ## Pull the latest enterprise/ submodule commit pinned by .gitmodules
	git submodule update --remote enterprise

.PHONY: build-enterprise
build-enterprise: submodule-init ## Build kurra with enterprise/ compiled in
	go build -tags enterprise -o $(BIN_DIR)/$(APP_NAME)-enterprise ./cmd/kurra

.PHONY: test-enterprise
test-enterprise: submodule-init ## Run the test suite with the enterprise build tag
	go test -tags enterprise ./...

.PHONY: lint-enterprise
lint-enterprise: submodule-init ## Run golangci-lint with the enterprise build tag
	golangci-lint run --build-tags enterprise ./...

.PHONY: ci-enterprise
ci-enterprise: fmt-check vet lint-enterprise test-enterprise ## Enterprise-aware subset of `make ci` — run only where enterprise/ is checked out
