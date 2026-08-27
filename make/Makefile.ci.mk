##@ CI

.PHONY: fmt
fmt: ## Format the codebase in place
	gofmt -l -w .

.PHONY: fmt-check
fmt-check: ## Fail if any file needs gofmt (no changes made — what CI runs)
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt needed on:"; echo "$$unformatted"; exit 1; \
	fi

.PHONY: vet
vet: ## Run go vet
	go vet ./...

.PHONY: lint
lint: ## Run golangci-lint (requires it installed: https://golangci-lint.run)
	golangci-lint run ./...

.PHONY: ci
ci: fmt-check vet lint test ## Run the full suite CI runs
