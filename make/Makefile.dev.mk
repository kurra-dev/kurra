##@ Development

.PHONY: run
run: ## Run the API server locally (prints a one-time admin token on first run)
	go run ./cmd/cachegate

.PHONY: dev-db
dev-db: ## Start local PostgreSQL (docker compose)
	docker compose -f deploy/docker-compose.dev.yml up -d

.PHONY: dev-db-down
dev-db-down: ## Stop local PostgreSQL
	docker compose -f deploy/docker-compose.dev.yml down
