##@ Dev login (Playwright e2e)

.PHONY: devlogin-seed
devlogin-seed: ## Seed the fixed dev-login user (idempotent) — needs `make dev-db` up first
	go run ./cmd/devseed

.PHONY: run-devlogin
run-devlogin: ## Run the API server with the static dev-only login endpoint enabled (see internal/devlogin) — Playwright e2e only, never for anything but a throwaway local dev environment. Needs `make devlogin-seed` first
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run -tags devlogin ./cmd/kurra
