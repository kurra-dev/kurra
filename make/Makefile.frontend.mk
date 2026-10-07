##@ Frontend (old web/, dormant)

# web/ is the old console. It is no longer built into the binary, served or
# supported, and is going to be deleted: nothing in `make build`, `make test`
# or `make ci` depends on these targets. The console is web-new/ (webnew-*).

.PHONY: frontend-install
frontend-install: ## Install web/ dependencies
	cd web && npm install

.PHONY: frontend-dev
frontend-dev: dev-tls-cert ## Run the web/ dev server with hot reload. Served over HTTPS using the shared dev-tls cert (see vite.config.ts) — run `make setup-dev` once to trust it. Proxies to a `make run` API started with KURRA_TLS_CERT_FILE/KURRA_TLS_KEY_FILE set (see .env.example) by default — a plain-HTTP `make run` or `make dev-up`'s container needs VITE_PROXY_TARGET overridden instead. Dormant: `make dev-up` serves the web-new console at :8080/dashboard/, not this.
	@echo "  Web UI: https://localhost:5173/dashboard/ (self-signed cert — trust it via 'make setup-dev' first)"
	@echo "  Proxying to $${VITE_PROXY_TARGET:-https://localhost:8080} — start 'make run' with the dev-tls cert set (see .env.example) if that's a plain-HTTP or nonexistent server"
	cd web && npm run dev

.PHONY: frontend-build
frontend-build: frontend-install ## Build web/ into web/dist (dormant: no longer embedded or served)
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
frontend-e2e: ## Run Playwright e2e tests — dormant, needs `make run` and `make frontend-dev` (or the built dist) already up
	cd web && npx playwright install --with-deps chromium
	cd web && npm run e2e

.PHONY: frontend-e2e-devlogin
frontend-e2e-devlogin: ## Run Playwright e2e including authenticated coverage (e2e/devlogin/) — needs `make devlogin-seed` and `make run DEVLOGIN=1` (not plain `make run`) plus `make frontend-dev` already up
	cd web && npx playwright install --with-deps chromium
	cd web && KURRA_E2E_DEVLOGIN=1 npm run e2e
