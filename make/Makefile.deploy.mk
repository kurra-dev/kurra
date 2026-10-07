##@ Deploy

.PHONY: prod-up
prod-up: ## Start the self-hosted production stack (deploy/docker-compose.yml) — needs deploy/.env, see deploy/README.md
	docker compose -f deploy/docker-compose.yml up -d

.PHONY: prod-down
prod-down: ## Stop the self-hosted production stack (keeps volumes — add -v by hand to also drop them)
	docker compose -f deploy/docker-compose.yml down

.PHONY: prod-pull
prod-pull: ## Pull the production stack's images (the published kurra image at its pinned/latest KURRA_IMAGE_TAG, plus postgres/rustfs)
	docker compose -f deploy/docker-compose.yml pull
