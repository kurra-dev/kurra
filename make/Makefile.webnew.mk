##@ Web-new

# web-new/ is the web console (the app, served at /dashboard/) and the design-system component library
# with its visual harness. The gallery is standalone; the app talks to a kurra server and builds into
# web-new/dist-app for the Go embed (`make build` runs webnew-app-build first). See web-new/CONTRIBUTING.md and README.md.

.PHONY: webnew-install
webnew-install: ## Install web-new/ dependencies
	cd web-new && npm install

.PHONY: webnew-dev
webnew-dev: ## Run the web-new gallery dev server with hot reload (port from KURRA_WEBNEW_PORT, default 5180: each agent picks its own)
	@echo "  Gallery: http://127.0.0.1:$${KURRA_WEBNEW_PORT:-5180}/"
	cd web-new && npm run dev

.PHONY: webnew-build
webnew-build: webnew-install ## Build the web-new gallery into web-new/dist
	cd web-new && npm run build

.PHONY: webnew-lint
webnew-lint: webnew-install ## Lint + typecheck web-new/ (ESLint with the kurra/* rules, then tsc)
	cd web-new && npm run lint

.PHONY: webnew-api-gen
webnew-api-gen: webnew-install ## Regenerate web-new's API types (src/app/lib/api-schema.gen.ts) from docs/openapi/swagger.yaml (commit the result; run `make openapi-gen EDITION=enterprise` first if the spec may be stale)
	cd web-new && npm run gen:api

.PHONY: webnew-api-check
webnew-api-check: webnew-install ## Fail if web-new's generated API types are stale relative to docs/openapi/swagger.yaml
	cd web-new && npm run gen:api:check

.PHONY: webnew-bundle-report
webnew-bundle-report: webnew-install ## Build web-new's app into a temp directory and report what the entry chunk ships and where its bytes come from (does not touch dist-app)
	cd web-new && npm run bundle:report

.PHONY: webnew-bundle-check
webnew-bundle-check: webnew-install ## Fail if web-new's entry chunk or stylesheet outgrows web-new/scripts/bundle-budget.json
	cd web-new && npm run bundle:check

.PHONY: webnew-test
webnew-test: webnew-install ## Run web-new's Vitest suite (unit, ARIA, keyboard, axe)
	cd web-new && npm run test

.PHONY: webnew-i18n-extract
webnew-i18n-extract: webnew-install ## Extract web-new's translatable messages into src/locales (commit the result)
	cd web-new && npm run i18n:extract

.PHONY: webnew-i18n-check
webnew-i18n-check: webnew-install ## Fail if web-new's catalogs are stale or do not compile (CI gate for translations)
	cd web-new && npm run i18n:check

# `make webnew-visual` runs every component's visual suite; `make webnew-visual C=icon` runs one.
# Needs the design-system spec checked out (KURRA_DS_DIR, default ../../kurra-design-system/design-system
# relative to web-new/) and Chromium (`npx playwright install chromium`). Captures missing references first.
.PHONY: webnew-visual
webnew-visual: webnew-install ## Visual + axe suite against the specimen: `make webnew-visual` (all) or `make webnew-visual C=icon`
	cd web-new && npx playwright install chromium
	cd web-new && npm run test:visual -- $(C)

# Runs the mocked-API app suite (web-new/e2e/app) on its own dev server; `make webnew-e2e-app T=mirrors` runs one spec file.
# The port comes from KURRA_WEBNEW_APP_PORT (default 5174): set it when another dev server already holds that port.
.PHONY: webnew-e2e-app
webnew-e2e-app: webnew-install ## Run web-new's mocked-API app e2e suite (Playwright): `make webnew-e2e-app` (all) or `make webnew-e2e-app T=mirrors`
	cd web-new && npx playwright install chromium
	cd web-new && npm run e2e:app -- $(T)

.PHONY: webnew-app-dev
webnew-app-dev: ## Run the web-new app dev server at https://localhost:5174/dashboard/ (proxies /api and /oauth to VITE_PROXY_TARGET, default https://localhost:8080)
	cd web-new && npm run dev:app

.PHONY: webnew-app-build
webnew-app-build: webnew-install ## Build the web-new app into web-new/dist-app (what the Go binary embeds, served under /dashboard/)
	cd web-new && npm run build:app
