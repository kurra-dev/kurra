##@ Build

.PHONY: build
build: ## Build the cachegate binary into bin/
	go build -o $(BIN_DIR)/$(APP_NAME) ./cmd/cachegate

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)
