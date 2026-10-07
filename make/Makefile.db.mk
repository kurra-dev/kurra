##@ Database

.PHONY: db-migration-new
db-migration-new: ## Generate a new migration pair (usage: make db-migration-new name=add_widgets)
	@if [ -z "$(name)" ]; then echo "usage: make db-migration-new name=<snake_case_name>"; exit 1; fi
	go run ./cmd/migrate create $(name)

.PHONY: db-migrate
db-migrate: ## Apply pending migrations (requires `make dev-deps`)
	go run ./cmd/migrate up

.PHONY: db-rollback
db-rollback: ## Roll back the last migration group (requires `make dev-deps`)
	go run ./cmd/migrate down

.PHONY: db-status
db-status: ## Show applied/pending migrations (requires `make dev-deps`)
	go run ./cmd/migrate status

.PHONY: audit-verify
audit-verify: ## Verify an audit_events hash chain (usage: make audit-verify [tenant=t1|org=org1], neither = system chain)
	go run ./cmd/auditverify $(if $(tenant),--tenant=$(tenant)) $(if $(org),--org=$(org))

# The compose profile the dev database belongs to: enterprise and saas share one.
DB_PROFILE = $(if $(filter oss,$(EDITION)),oss,enterprise)

.PHONY: db-reset
db-reset: ## Wipe dev-db back to an empty database (drops the data volume, re-migrates); EDITION=enterprise|saas resets the enterprise stack's volume
	$(DEV_COMPOSE) --profile $(DB_PROFILE) down -v
	$(DEV_COMPOSE) --profile $(DB_PROFILE) up -d
	@echo "waiting for postgres..."
	@until $(DEV_COMPOSE) exec -T postgres pg_isready -U kurra >/dev/null 2>&1; do sleep 1; done
	go run ./cmd/migrate up
