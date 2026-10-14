##@ API docs

# Rendering and linting kurra's OpenAPI surface with Redocly CLI. The spec
# itself is generated elsewhere — `make openapi-gen` (swag, needs the
# enterprise submodule) writes docs/openapi/swagger.{json,yaml} from
# internal/app/run.go's annotations and docs/openapi/api.md; everything here
# only consumes it, and the sidebar ordering comes with it. Lint rules and
# rendering options live in redocly.yaml.
#
# Not wired into `make ci`: these need node/npx, and the served /docs page
# doesn't depend on them (docs/openapi/embed.go ships a vendored Redoc
# bundle that reads swagger.json directly).
REDOCLY_VERSION := 2.54.3
REDOCLY         := npx --yes @redocly/cli@$(REDOCLY_VERSION)

.PHONY: api-docs-lint
api-docs-lint: ## Lint docs/openapi with redocly.yaml's ruleset
	$(REDOCLY) lint

.PHONY: api-docs-bundle
api-docs-bundle: ## Bundle the spec into one self-contained bin/openapi.json (what you hand a client generator or Postman)
	@mkdir -p $(BIN_DIR)
	$(REDOCLY) bundle kurra@v1 -o $(BIN_DIR)/openapi.json

.PHONY: api-docs-build
api-docs-build: ## Render the API reference to bin/api-reference.html (single self-contained file)
	@mkdir -p $(BIN_DIR)
	$(REDOCLY) build-docs kurra@v1 -o $(BIN_DIR)/api-reference.html
	@echo "==> $(BIN_DIR)/api-reference.html — open it directly, no server needed"
