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

# Base ref this branch's changes are compared against. GitHub Actions sets
# GITHUB_BASE_REF on pull_request events; override either for local use
# against a differently-named default branch.
MIGRATION_ISOLATION_BASE ?= master

.PHONY: check-migration-isolation
check-migration-isolation: ## Fail if a migration and application code changed in the same diff
	@base_ref="$${GITHUB_BASE_REF:-$(MIGRATION_ISOLATION_BASE)}"; \
	base="$$(git merge-base "$$base_ref" HEAD 2>/dev/null)"; \
	if [ -z "$$base" ]; then \
		echo "check-migration-isolation: can't resolve base ref '$$base_ref' — skipping"; \
		exit 0; \
	fi; \
	changed="$$(git diff --name-only "$$base" HEAD)"; \
	migrations="$$(echo "$$changed" | grep '^internal/db/migrations/' || true)"; \
	code="$$(echo "$$changed" | grep -E '\.go$$|^go\.(mod|sum)$$' || true)"; \
	if [ -n "$$migrations" ] && [ -n "$$code" ]; then \
		echo "Migrations and application code changed in the same diff (against $$base_ref):"; \
		echo; echo "migrations:"; echo "$$migrations" | sed 's/^/  /'; \
		echo; echo "code:"; echo "$$code" | sed 's/^/  /'; \
		echo; \
		echo "Split these into separate commits/PRs — a migration needs to ship"; \
		echo "(and be rollback-able) independently of the code that depends on it."; \
		exit 1; \
	fi

.PHONY: ci
ci: fmt-check vet lint test check-migration-isolation frontend-build frontend-lint frontend-test ## Run the full suite CI runs. openapi-check needs enterprise/ — see ci-enterprise.

.PHONY: ci-full
ci-full: ci test-db test-s3 ## ci, plus Postgres/minio-backed integration tests (needs dev-db/dev-minio, or ci.yml's own service containers, already up)
