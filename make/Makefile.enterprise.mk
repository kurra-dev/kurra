##@ Enterprise

.PHONY: submodule-init
submodule-init: ## Clone/init the private enterprise/ submodule (requires access to kurra-dev/kurra-enterprise)
	git submodule update --init --recursive enterprise

.PHONY: submodule-update
submodule-update: ## Pull the latest enterprise/ submodule commit pinned by .gitmodules
	git submodule update --remote enterprise

.PHONY: build-enterprise
build-enterprise: submodule-init ## Build kurra with enterprise/ compiled in
	go build -tags enterprise -o $(BIN_DIR)/$(APP_NAME)-enterprise ./cmd/kurra

.PHONY: test-enterprise
test-enterprise: submodule-init ## Run the test suite with the enterprise build tag
	go test -tags enterprise ./...

.PHONY: lint-enterprise
lint-enterprise: submodule-init ## Run golangci-lint with the enterprise build tag
	golangci-lint run --build-tags enterprise ./...

## docs/openapi is one merged spec covering OSS + enterprise admin routes
## together (enterprise-only operations carry an extra "enterprise" tag —
## see enterprise/helmvirtual/admin.go et al.) rather than a second,
## separate doc tree: a customer using kurra shouldn't have to know which
## doc set their own deployment corresponds to. Generating/verifying it
## needs the enterprise build tag (to see the enterprise-only
## annotations) and so, transitively, submodule-init — this is the one
## place that dependency is unavoidable, unlike build/test/lint. Building
## and running kurra itself never needs this: swag only regenerates
## swagger.json/swagger.yaml (--outputTypes json,yaml, no docs.go) and
## embed.go statically embeds swagger.json with no import on enterprise/,
## so an OSS-only `go build` picks up the last-committed spec with no
## submodule access required.
.PHONY: openapi-gen
openapi-gen: submodule-init ## Regenerate docs/openapi's swagger.json/.yaml (needs: go install github.com/swaggo/swag/cmd/swag@latest)
	GOFLAGS=-tags=enterprise swag init -g cmd/kurra/main.go -o docs/openapi --parseDependency --parseInternal --outputTypes json,yaml

.PHONY: openapi-check
openapi-check: submodule-init ## Fail if docs/openapi's swagger.json/.yaml are stale relative to the @-annotations (what ci-enterprise runs)
	@tmp="$$(mktemp -d)"; \
	GOFLAGS=-tags=enterprise swag init -g cmd/kurra/main.go -o "$$tmp" --parseDependency --parseInternal --outputTypes json,yaml >/dev/null; \
	if ! diff -q docs/openapi/swagger.json "$$tmp/swagger.json" >/dev/null 2>&1 || ! diff -q docs/openapi/swagger.yaml "$$tmp/swagger.yaml" >/dev/null 2>&1; then \
		echo "docs/openapi is stale — run 'make openapi-gen' and commit the result:"; \
		diff -u docs/openapi/swagger.json "$$tmp/swagger.json" || true; \
		diff -u docs/openapi/swagger.yaml "$$tmp/swagger.yaml" || true; \
		rm -rf "$$tmp"; \
		exit 1; \
	fi; \
	rm -rf "$$tmp"

.PHONY: ci-enterprise
ci-enterprise: fmt-check vet lint-enterprise test-enterprise openapi-check ## Enterprise-aware subset of `make ci` — run only where enterprise/ is checked out
