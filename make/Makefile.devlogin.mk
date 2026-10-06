##@ Dev login and personas (local dev only)

.PHONY: devlogin-seed
devlogin-seed: ## Seed the fixed dev-login user (idempotent) — needs `make dev-db` up first
	go run ./cmd/devseed

.PHONY: run-devlogin
run-devlogin: ## Run the API server with the static dev-only login endpoint enabled (see internal/devlogin) — Playwright e2e only, never for anything but a throwaway local dev environment. Needs `make devlogin-seed` first
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run -tags devlogin ./cmd/kurra

.PHONY: dev-personas-seed
dev-personas-seed: ## Re-seed the persona users (dev-up and dev-up-ee already do) after editing cmd/devpersonas — idempotent, needs the dev stack up
	docker compose -f deploy/docker-compose.dev.yml --profile oss --profile personas run --rm --no-deps devpersonas

.PHONY: check-no-devlogin
check-no-devlogin: ## Fail if the dev login/persona code is reachable from a default build or the built web-new app
	@if go list -deps ./cmd/kurra | grep -q 'kurra/internal/devlogin'; then \
		echo "internal/devlogin is linked into a default build" >&2; exit 1; fi
	@if [ -d web-new/dist-app/assets ] && grep -rlE 'oauth/devlogin' web-new/dist-app/assets >/dev/null 2>&1; then \
		echo "persona switcher code found in web-new/dist-app" >&2; exit 1; fi
	@echo "ok: no dev login code in default builds"
