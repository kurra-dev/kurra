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
frontend-client-gen: ## Regenerate the typed API client from docs/openapi/swagger.yaml (placeholder)
	@echo "frontend-client-gen: not yet implemented — see the frontend plan §6"

.PHONY: frontend-e2e
frontend-e2e: ## Run Playwright e2e tests against `make run` + `make frontend-dev` (placeholder)
	@echo "frontend-e2e: not yet implemented — see the frontend plan §9"
