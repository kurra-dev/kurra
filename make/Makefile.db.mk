##@ Database

.PHONY: db-migration-new
db-migration-new: ## Generate a new migration pair (usage: make db-migration-new name=add_widgets)
	@if [ -z "$(name)" ]; then echo "usage: make db-migration-new name=<snake_case_name>"; exit 1; fi
	go run ./cmd/migrate create $(name)

.PHONY: db-migrate
db-migrate: ## Apply pending migrations (requires `make dev-db`)
	go run ./cmd/migrate up

.PHONY: db-rollback
db-rollback: ## Roll back the last migration group (requires `make dev-db`)
	go run ./cmd/migrate down

.PHONY: db-status
db-status: ## Show applied/pending migrations (requires `make dev-db`)
	go run ./cmd/migrate status
