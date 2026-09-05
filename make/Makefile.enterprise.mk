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

## Local dev enterprise stack — see the licensing design's "Local dev
## enterprise stack" section for the full design. license-keypair
## generates a throwaway ed25519 signing key (deploy/dev-license/,
## gitignored, never a real signing key — enterprise/license/devkey.go's
## doc explains why it can't be used against a real customer binary
## regardless); license-generate mints a fully-featured license under
## it; dev-up-ee builds an enterprise image with that key's public half
## compiled in and starts the stack with it.
devLicenseDir := deploy/dev-license

.PHONY: license-keypair
license-keypair: submodule-init ## Generate the local dev license signing keypair (deploy/dev-license/) — no-op if one already exists
	@if [ -f $(devLicenseDir)/private.key ]; then \
		echo "$(devLicenseDir)/private.key already exists — remove $(devLicenseDir)/ first to regenerate (then re-run 'make dev-up-ee' to rebuild the image around the new key)"; \
	else \
		mkdir -p $(devLicenseDir); \
		go run -tags enterprise ./enterprise/license/cmd/mint -generate-keypair \
			-priv-out $(devLicenseDir)/private.key -pub-out $(devLicenseDir)/public.key; \
		echo "Generated $(devLicenseDir)/{private,public}.key"; \
	fi

.PHONY: license-generate
license-generate: license-keypair ## Mint a fresh, fully-featured dev license (deploy/dev-license/license) under the local dev keypair
	go run -tags enterprise ./enterprise/license/cmd/mint \
		-private-key "$$(cat $(devLicenseDir)/private.key)" \
		-key-id dev -org "*" \
		-features sso,advanced_rbac,artifact_governance,sbom \
		-max-tenants 1000 -max-upstreams 1000 \
		-expires-in 8760h \
		-out $(devLicenseDir)/license
	@echo "Minted $(devLicenseDir)/license — org=*, every feature, 1000/1000 limits, 1y expiry"

.PHONY: dev-up-ee
dev-up-ee: license-generate ## Start the full local dev stack with the enterprise build + a dynamically generated, fully-featured dev license
	KURRA_DEV_LICENSE_PUBLIC_KEY="$$(cat $(devLicenseDir)/public.key)" \
		docker compose -f deploy/docker-compose.dev.yml --profile enterprise up -d --build kurra-ee
	@echo "==> Waiting for kurra-ee's general (:8080, TLS) and OCI (:8081) listeners"
	@for i in $$(seq 1 90); do \
		curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 && curl -sf http://localhost:8081/v2/ >/dev/null 2>&1 && break; \
		sleep 1; \
	done
	@curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 || { \
		echo "kurra-ee's :8080 listener never became healthy — check: docker compose -f deploy/docker-compose.dev.yml logs kurra-ee" >&2; exit 1; }
	@echo "==> Seeding a test image into the local registry (hello-world, needs internet access once)"
	@if curl -sf http://localhost:5001/v2/library/hello-world/tags/list 2>/dev/null | grep -q latest; then \
		echo "    already seeded"; \
	else \
		docker pull hello-world:latest >/dev/null && \
		docker tag hello-world:latest localhost:5001/library/hello-world:latest && \
		docker push localhost:5001/library/hello-world:latest >/dev/null; \
	fi
	@echo ""
	@echo "==> Ready. Enterprise build, license: $(devLicenseDir)/license (org=*, every feature, 1000/1000 limits, 1y expiry)"
	@echo "    'make dev-up's own output covers login/token/upstream details — same fixtures, same tokens, this is just a different kurra binary."
	@echo ""
	@echo "  Web UI: https://localhost:8080/dashboard/ (self-signed cert — trust it via 'make setup-dev' first)"
	@echo ""

.PHONY: dev-down-ee
dev-down-ee: ## Stop the enterprise dev stack (make dev-up-ee)
	docker compose -f deploy/docker-compose.dev.yml --profile enterprise down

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
