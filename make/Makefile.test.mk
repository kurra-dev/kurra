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
# The registry mounts a blob without `from` from any repository of the same
# registry, and refuses to delete a blob while a manifest still names it.
OCI_AUTOMATIC_CROSSMOUNT ?= true
OCI_DELETE_MANIFEST_BEFORE_BLOBS ?= 1
# The suite runs one category at a time, each in repositories of its own: the
# registry refuses to take a deleted manifest's digest again, and the
# categories push and delete the same content.
OCI_CONFORMANCE_CATEGORIES ?= PULL PUSH CONTENT_DISCOVERY CONTENT_MANAGEMENT

.PHONY: test-conformance-oci-hosted
test-conformance-oci-hosted: ## Run the OCI Distribution conformance suite (container) against the hosted registry engine over in-memory stores
	@mkdir -p $(CURDIR)/bin/oci-conformance
	go test -c -o $(CURDIR)/bin/oci-conformance/ociwire.test ./internal/ociwire/
	@OCI_CONFORMANCE_LISTEN=0.0.0.0:$(OCI_CONFORMANCE_PORT) $(CURDIR)/bin/oci-conformance/ociwire.test -test.run TestServeForConformance -test.timeout 10m >$(CURDIR)/bin/oci-conformance/serve.log 2>&1 & \
	pid=$$!; sleep 2; status=0; \
	for category in $(OCI_CONFORMANCE_CATEGORIES); do \
		flags=""; \
		for c in PULL PUSH CONTENT_DISCOVERY CONTENT_MANAGEMENT; do \
			on=0; if [ "$$c" = "$$category" ]; then on=1; fi; \
			flags="$$flags -e OCI_TEST_$$c=$$on"; \
		done; \
		ns=$$(echo $$category | tr 'A-Z_' 'a-z-'); \
		docker run --rm -e OCI_ROOT_URL=http://host.docker.internal:$(OCI_CONFORMANCE_PORT) \
			-e OCI_NAMESPACE=myorg/$$ns -e OCI_CROSSMOUNT_NAMESPACE=myorg/$$ns-other $$flags \
			-e OCI_AUTOMATIC_CROSSMOUNT=$(OCI_AUTOMATIC_CROSSMOUNT) -e OCI_DELETE_MANIFEST_BEFORE_BLOBS=$(OCI_DELETE_MANIFEST_BEFORE_BLOBS) \
			-v $(CURDIR)/bin/oci-conformance:/report -e OCI_REPORT_DIR=/report $(OCI_CONFORMANCE_IMAGE) || status=1; \
	done; \
	kill -INT $$pid; wait $$pid; exit $$status

.PHONY: test-conformance-oci-hosted-live
test-conformance-oci-hosted-live: ## The same OCI conformance run over a fresh registry in dev-db and the dev bucket (needs dev-db and dev-rustfs)
	OCI_CONFORMANCE_LIVE=1 \
	KURRA_TEST_DATABASE_URL="$(DEV_DATABASE_URL)" \
	KURRA_TEST_S3_ENDPOINT="$(DEV_S3_ENDPOINT)" KURRA_TEST_S3_BUCKET="$(DEV_S3_BUCKET)" \
	KURRA_TEST_S3_REGION="us-east-1" \
	KURRA_TEST_S3_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" KURRA_TEST_S3_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	$(MAKE) test-conformance-oci-hosted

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
