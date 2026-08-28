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

.PHONY: test-s3
test-s3: ## Run S3-backed storage tests against dev-minio (requires `make dev-minio`)
	CACHEGATE_TEST_S3_ENDPOINT="$(DEV_S3_ENDPOINT)" \
	CACHEGATE_TEST_S3_BUCKET="$(DEV_S3_BUCKET)" \
	CACHEGATE_TEST_S3_REGION="us-east-1" \
	CACHEGATE_TEST_S3_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" \
	CACHEGATE_TEST_S3_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	go test ./internal/storage/s3/...
