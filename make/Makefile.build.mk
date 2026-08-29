##@ Build

.PHONY: build
build: ## Build the cachegate binary into bin/
	go build -o $(BIN_DIR)/$(APP_NAME) ./cmd/cachegate

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)

.PHONY: openapi-gen
openapi-gen: ## Regenerate docs/openapi from the @-annotations in internal/api (needs: go install github.com/swaggo/swag/cmd/swag@latest)
	swag init -g cmd/cachegate/main.go -o docs/openapi --parseDependency --parseInternal
	gofmt -w docs/openapi

.PHONY: openapi-check
openapi-check: ## Fail if docs/openapi is stale relative to the @-annotations (what CI runs)
	@tmp="$$(mktemp -d)"; \
	mkdir "$$tmp/openapi"; \
	swag init -g cmd/cachegate/main.go -o "$$tmp/openapi" --parseDependency --parseInternal >/dev/null; \
	gofmt -w "$$tmp/openapi"; \
	if ! diff -rq docs/openapi "$$tmp/openapi" >/dev/null 2>&1; then \
		echo "docs/openapi is stale — run 'make openapi-gen' and commit the result:"; \
		diff -rq docs/openapi "$$tmp/openapi" || true; \
		rm -rf "$$tmp"; \
		exit 1; \
	fi; \
	rm -rf "$$tmp"
