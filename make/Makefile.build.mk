##@ Build

.PHONY: build
build: webnew-app-build ## Build the web console (web-new/dist-app, served at /dashboard/), then the kurra binary into bin/
	go build -o $(BIN_DIR)/$(APP_NAME) ./cmd/kurra

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR)

## openapi-gen/openapi-check live in Makefile.enterprise.mk, not here: the
## published spec is one merged doc covering OSS + enterprise routes (see
## contributing/api.md and the "Extending kurra" section of
## the architecture doc), and generating or verifying that superset needs
## the private enterprise/ submodule + build tag either way. A plain
## clone with no submodule access can still `go build`/`make test`/`make
## ci` — docs/openapi's generated docs.go is static embedded JSON with no
## import on enterprise/, so consuming the committed spec has no such
## dependency, only regenerating/checking it does.
