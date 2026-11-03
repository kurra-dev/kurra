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

.PHONY: db-reset
db-reset: ## Wipe the dev stack's database back to empty (a new Postgres pod) and re-migrate; with kurra in the cluster it restarts, bootstraps again and gets a fresh token and bucket
	$(KIND_ENV) deploy/kind/kind.sh reset-db
	go run ./cmd/migrate up
