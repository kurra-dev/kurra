##@ Frontend

# One app, one build — OSS and enterprise-tier screens ship in the same
# bundle, gated at runtime by license/entitlement, not by build target.
# See the frontend plan §3, §4.

.PHONY: frontend-install
frontend-install: ## Install web/ dependencies
	cd web && npm install

.PHONY: frontend-dev
frontend-dev: ## Run the web/ dev server against a locally running `make run` API (use `make dev-up` instead for the full docker-compose stack, which starts this for you)
	cd web && npm run dev

.PHONY: frontend-build
frontend-build: frontend-install ## Build web/ into web/dist (the artifact `make build` go:embeds)
	cd web && npm run build

# Depends on frontend-build, not just frontend-install: TanStack Router's
# generated route tree (src/routeTree.gen.ts, gitignored) is only written
# as a side effect of `vite build`/`vite dev`, and typecheck needs it.
.PHONY: frontend-lint
frontend-lint: frontend-build ## Lint + typecheck web/
	cd web && npm run lint

.PHONY: frontend-test
frontend-test: frontend-install ## Run web/'s Vitest suite
	cd web && npm run test

.PHONY: frontend-client-gen
frontend-client-gen: frontend-install ## Regenerate web/src/lib/api-schema.gen.ts from docs/openapi/swagger.yaml
	@echo "==> Run 'make openapi-gen' first if docs/openapi might be stale (needs submodule-init + swag)"
	cd web && npm run generate:api-schema

.PHONY: frontend-e2e
frontend-e2e: ## Run Playwright e2e tests — needs `make run` (KURRA_WEB_UI_ENABLED=true) and `make frontend-dev` (or the built dist) already up
	cd web && npx playwright install --with-deps chromium
	cd web && npm run e2e
