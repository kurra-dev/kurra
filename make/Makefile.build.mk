##@ Build

.PHONY: build
build: webnew-app-build $(EDITION_DEPS) ## Build the web console (web/dist-app, served at /dashboard/), then the kurra binary into bin/ — EDITION=enterprise|saas compiles in the private enterprise/ code (bin/kurra-<edition>)
	go build $(GO_TAGS_FLAG) -ldflags "$(VERSION_LDFLAGS)" -o $(BIN_DIR)/$(BIN_NAME) ./cmd/kurra

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)

.PHONY: container-build
container-build: ## Build the kurra container image
	docker build -f deploy/Dockerfile --build-arg GO_LDFLAGS="$(VERSION_LDFLAGS)" -t $(IMAGE) .

# enterprise/ is a private git submodule, empty on a plain clone. These live
# here, not in enterprise/make/, so a clone that has not initialised it can
# still bootstrap it.
.PHONY: submodule-init
submodule-init: ## Clone/init the private enterprise/ submodule (requires access to kurra-dev/kurra-enterprise)
	git submodule update --init --recursive enterprise

.PHONY: submodule-update
submodule-update: ## Pull the latest enterprise/ submodule commit pinned by .gitmodules
	git submodule update --remote enterprise

## openapi-gen/openapi-check live in Makefile.enterprise.mk, not here: the
## published spec is one merged doc covering OSS + enterprise routes (see
## contributing/api.md and the "Extending kurra" section of
## the architecture doc), and generating or verifying that superset needs
## the private enterprise/ submodule + build tag either way. A plain
## clone with no submodule access can still `go build`/`make test`/`make
## ci` — docs/openapi's generated docs.go is static embedded JSON with no
## import on enterprise/, so consuming the committed spec has no such
## dependency, only regenerating/checking it does.
