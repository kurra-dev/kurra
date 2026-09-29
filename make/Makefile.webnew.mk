##@ Web-new

# web-new/ is the design-system component library and its visual harness, developed beside web/
# until it replaces it. Standalone: no Go embed, no API. See web-new/CONTRIBUTING.md.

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

.PHONY: webnew-test
webnew-test: webnew-install ## Run web-new's Vitest suite (unit, ARIA, keyboard, axe)
	cd web-new && npm run test

# `make webnew-visual` runs every component's visual suite; `make webnew-visual C=icon` runs one.
# Needs the design-system spec checked out (KURRA_DS_DIR, default ../../kurra-design-system/design-system
# relative to web-new/) and Chromium (`npx playwright install chromium`). Captures missing references first.
.PHONY: webnew-visual
webnew-visual: webnew-install ## Visual + axe suite against the specimen: `make webnew-visual` (all) or `make webnew-visual C=icon`
	cd web-new && npx playwright install chromium
	cd web-new && npm run test:visual -- $(C)
