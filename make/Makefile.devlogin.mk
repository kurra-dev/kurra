##@ Dev login and personas (local dev only)

.PHONY: devlogin-seed
devlogin-seed: ## Seed the fixed dev-login user (idempotent) — needs `make dev-db` up first
	go run ./cmd/devseed

.PHONY: run-devlogin
run-devlogin: ## Run the API server with the static dev-only login endpoint enabled (see internal/devlogin) — Playwright e2e only, never for anything but a throwaway local dev environment. Needs `make devlogin-seed` first
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run -tags devlogin ./cmd/kurra

.PHONY: dev-up-personas
dev-up-personas: ## Start the dev stack with the persona switcher built in (devlogin tag) and one user per role seeded — local dev only. Then `make webnew-app-dev`. For the enterprise stack: KURRA_DEV_BUILD_TAGS=devlogin make dev-up-ee, then make dev-personas-seed
	KURRA_DEV_BUILD_TAGS=devlogin KURRA_DEV_IMAGE_SUFFIX=-personas $(MAKE) dev-up
	@$(MAKE) dev-personas-seed
	@echo ""
	@echo "==> Persona switcher ready. Run 'make webnew-app-dev', then sign in at"
	@echo "    https://localhost:5174/dashboard-new/dev-signin.html and use the persona pill (see web-new/README.md)."

.PHONY: dev-personas-seed
dev-personas-seed: ## Seed or re-sync the persona users (one per system and custom role, across two tenants and two orgs, plus enterprise org-level roles when enterprise/ is checked out) against the running dev stack — idempotent
	KURRA_DEVPERSONAS_TAGS=$(if $(wildcard enterprise/orgrbac),enterprise) docker compose -f deploy/docker-compose.dev.yml --profile personas run --rm --no-deps devpersonas

.PHONY: check-no-devlogin
check-no-devlogin: ## Fail if the dev login/persona code is reachable from a default build or the built web-new app
	@if go list -deps ./cmd/kurra | grep -q 'kurra/internal/devlogin'; then \
		echo "internal/devlogin is linked into a default build" >&2; exit 1; fi
	@if [ -d web-new/dist-app/assets ] && grep -rlE 'oauth/devlogin' web-new/dist-app/assets >/dev/null 2>&1; then \
		echo "persona switcher code found in web-new/dist-app" >&2; exit 1; fi
	@echo "ok: no dev login code in default builds"
