##@ CI

# vendor/ is third-party code we don't own; .claude/worktrees/ holds other
# agents' checkouts of this same repo — neither belongs to "the codebase"
# gofmt should touch.
GOFMT_FILES = find . \( -name vendor -o -path '*/.claude/worktrees' \) -prune -o -name '*.go' -print

.PHONY: fmt
fmt: ## Format the codebase in place
	gofmt -l -w $$($(GOFMT_FILES))

.PHONY: fmt-check
fmt-check: ## Fail if any file needs gofmt (no changes made — what CI runs)
	@unformatted="$$(gofmt -l $$($(GOFMT_FILES)))"; \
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
ci: fmt-check vet lint test check-no-devlogin frontend-build frontend-lint frontend-test ## Run the full suite CI runs. openapi-check needs enterprise/ — see ci-enterprise.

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
