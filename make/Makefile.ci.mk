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

# test-db/test-s3 each scope go test to one package
# (internal/db/..., internal/storage/s3/...); their Postgres/rustfs-backed
# tests self-skip without the KURRA_TEST_* env vars regardless of which
# `go test` invocation runs them (see each test file's own t.Skip). So
# one `go test ./...` with both sets of vars exported covers everything
# test-db/test-s3 do plus the rest of the suite in a single pass, instead
# of three separate invocations — what ci.yml's unit-tests job actually
# runs (ci-full below is the local-dev/one-shot equivalent).
.PHONY: test-full
test-full: ## go test ./... with Postgres/rustfs env vars set from the DEV_* defaults (needs dev-db/dev-rustfs, or ci.yml's own service containers, already up)
	KURRA_TEST_DATABASE_URL="$(DEV_DATABASE_URL)" \
	KURRA_TEST_S3_ENDPOINT="$(DEV_S3_ENDPOINT)" KURRA_TEST_S3_BUCKET="$(DEV_S3_BUCKET)" \
	KURRA_TEST_S3_REGION="us-east-1" \
	KURRA_TEST_S3_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" KURRA_TEST_S3_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	go test ./...

.PHONY: ci-full
ci-full: ci test-full ## ci, but test-full runs against live Postgres/rustfs instead of self-skipping those tests (needs dev-db/dev-rustfs, or ci.yml's own service containers, already up)
