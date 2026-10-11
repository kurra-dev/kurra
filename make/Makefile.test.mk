##@ Test

.PHONY: test
test: $(EDITION_DEPS) ## Run the test suite (live-service tests self-skip without the services); EDITION=enterprise|saas adds that edition's build tags
	go test -timeout $(GO_TEST_TIMEOUT) $(GO_TAGS_FLAG) ./...

# Go's default of ten minutes per package is too close for the hosted Maven package, whose Gradle client test runs
# for four to nine minutes depending on the machine's load.
GO_TEST_TIMEOUT ?= 30m

# One `go test ./...` with every KURRA_TEST_* variable set covers the
# Postgres, rustfs and Valkey backed packages together with the rest of the
# suite, which is what ci.yml's unit-tests job runs.
.PHONY: test-full
test-full: $(EDITION_DEPS) ## go test ./... with the Postgres/rustfs (and Valkey for EDITION=enterprise|saas) env set from the DEV_* defaults — needs `make dev-deps`, or STACK=isolated for `make test-stack-up`'s stack
	$(TEST_ENV) go test -timeout $(GO_TEST_TIMEOUT) $(GO_TAGS_FLAG) ./...

.PHONY: test-aws-s3
test-aws-s3: ## Opt-in: storage conformance against a real AWS bucket; env KURRA_TEST_AWS_BUCKET+_REGION (required), _ROLE_ARN+_EXTERNAL_ID (assume role), _KMS_KEY_ID (SSE-KMS), _SOURCE_IP_CONDITION=1 (aws:SourceIp policy). Never run in CI
	@if [ -z "$$KURRA_TEST_AWS_BUCKET" ] || [ -z "$$KURRA_TEST_AWS_REGION" ]; then \
		echo "set KURRA_TEST_AWS_BUCKET and KURRA_TEST_AWS_REGION (credentials come from the AWS default chain)"; exit 1; \
	fi
	go test -count=1 -v -run 'TestConformance_AWS|TestAWS_' ./internal/storage/s3/

# The isolated stack's ports and project name are set in the root Makefile.
TEST_STACK_COMPOSE = KURRA_TEST_STACK_NAME=$(KURRA_TEST_STACK_NAME) KURRA_TEST_PG_PORT=$(KURRA_TEST_PG_PORT) \
	KURRA_TEST_RUSTFS_PORT=$(KURRA_TEST_RUSTFS_PORT) docker compose -f deploy/docker-compose.test.yml

.PHONY: test-stack-up
test-stack-up: ## Start the isolated test Postgres + rustfs (own project name and ports; see deploy/docker-compose.test.yml) for `make test-full STACK=isolated`
	$(TEST_STACK_COMPOSE) up -d --wait postgres rustfs
	$(TEST_STACK_COMPOSE) run --rm rustfs-init >/dev/null 2>&1 || true

.PHONY: test-stack-down
test-stack-down: ## Remove the isolated test stack and its data
	$(TEST_STACK_COMPOSE) down -v --remove-orphans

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
test-conformance-oci-hosted-live: ## The same OCI conformance run over a fresh registry in dev-db and the dev bucket (needs `make dev-deps`)
	OCI_CONFORMANCE_LIVE=1 $(TEST_ENV) $(MAKE) test-conformance-oci-hosted

.PHONY: coverage
coverage: ## Generate code coverage (HTML=1 also opens the HTML report)
	go test -v -race -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out
	$(if $(HTML),go tool cover -html=coverage.out)
