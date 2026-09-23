##@ Container

.PHONY: container-build
container-build: ## Build the kurra container image
	docker build -f deploy/Dockerfile -t $(IMAGE) .

.PHONY: container-run
container-run: ## Run the container image locally (talks to dev-db via host.docker.internal)
	docker run --rm -p 8080:8080 \
		-e KURRA_DATABASE_URL="postgres://kurra:kurra@host.docker.internal:5432/kurra?sslmode=disable" \
		$(IMAGE)

.PHONY: prod-up
prod-up: ## Start the self-hosted production stack (deploy/docker-compose.yml) — needs deploy/.env, see deploy/README.md
	docker compose -f deploy/docker-compose.yml up -d

.PHONY: prod-down
prod-down: ## Stop the self-hosted production stack (keeps volumes — add -v by hand to also drop them)
	docker compose -f deploy/docker-compose.yml down

.PHONY: prod-pull
prod-pull: ## Pull the production stack's images (the published kurra image at its pinned/latest KURRA_IMAGE_TAG, plus postgres/rustfs)
	docker compose -f deploy/docker-compose.yml pull
