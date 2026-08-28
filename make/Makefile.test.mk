##@ Test

.PHONY: test
test: ## Run the test suite (Postgres-backed tests self-skip without dev-db)
	go test ./...

.PHONY: test-db
test-db: ## Run Postgres-backed integration tests against dev-db (requires `make dev-db`)
	CACHEGATE_TEST_DATABASE_URL="$(DEV_DATABASE_URL)" go test ./internal/db/...

.PHONY: test-valkey
test-valkey: ## Run Valkey-backed rate-limit tests against dev-valkey (requires `make dev-valkey`)
	CACHEGATE_TEST_VALKEY_ADDR="$(DEV_VALKEY_ADDR)" go test ./internal/ratelimit/valkey/...
