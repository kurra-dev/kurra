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

OCI_CONFORMANCE_IMAGE ?= ghcr.io/opencontainers/distribution-spec/conformance:v1.1.0
OCI_CONFORMANCE_PORT  ?= 5077
# Deleting content is not offered yet, so its tests stay off by default.
OCI_TEST_CONTENT_MANAGEMENT ?= 0

.PHONY: test-conformance-oci-hosted
test-conformance-oci-hosted: ## Run the OCI Distribution conformance suite (container) against the hosted registry engine over in-memory stores
	@mkdir -p $(CURDIR)/bin/oci-conformance
	go test -c -o $(CURDIR)/bin/oci-conformance/ociwire.test ./internal/ociwire/
	@OCI_CONFORMANCE_LISTEN=0.0.0.0:$(OCI_CONFORMANCE_PORT) $(CURDIR)/bin/oci-conformance/ociwire.test -test.run TestServeForConformance -test.timeout 10m >$(CURDIR)/bin/oci-conformance/serve.log 2>&1 & \
	pid=$$!; sleep 2; \
	docker run --rm -e OCI_ROOT_URL=http://host.docker.internal:$(OCI_CONFORMANCE_PORT) \
		-e OCI_NAMESPACE=myorg/myrepo -e OCI_CROSSMOUNT_NAMESPACE=myorg/other \
		-e OCI_TEST_PULL=1 -e OCI_TEST_PUSH=1 -e OCI_TEST_CONTENT_DISCOVERY=1 -e OCI_TEST_CONTENT_MANAGEMENT=$(OCI_TEST_CONTENT_MANAGEMENT) \
		-v $(CURDIR)/bin/oci-conformance:/report -e OCI_REPORT_DIR=/report $(OCI_CONFORMANCE_IMAGE); \
	status=$$?; kill -INT $$pid; exit $$status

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
