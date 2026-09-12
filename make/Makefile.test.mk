##@ Test

.PHONY: test
test: ## Run the test suite (Postgres-backed tests self-skip without dev-db)
	go test ./...

.PHONY: test-db
test-db: ## Run Postgres-backed integration tests against dev-db (requires `make dev-db`)
	KURRA_TEST_DATABASE_URL="$(DEV_DATABASE_URL)" go test ./internal/db/...

.PHONY: test-s3
test-s3: ## Run S3-backed storage tests against dev-rustfs (requires `make dev-rustfs`)
	KURRA_TEST_S3_ENDPOINT="$(DEV_S3_ENDPOINT)" \
	KURRA_TEST_S3_BUCKET="$(DEV_S3_BUCKET)" \
	KURRA_TEST_S3_REGION="us-east-1" \
	KURRA_TEST_S3_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" \
	KURRA_TEST_S3_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	go test ./internal/storage/s3/...

.PHONY: coverage
coverage: ## Generate code coverage
	go test -v -race -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out

.PHONY: coverage-report
coverage-report: ## Generate code coverage and show report
	@if [ ! -f coverage.out ]; then \
		$(MAKE) coverage; \
	fi
	go tool cover -html=coverage.out
