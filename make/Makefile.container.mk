##@ Container

.PHONY: container-build
container-build: ## Build the kurra container image
	docker build -f deploy/Dockerfile -t $(IMAGE) .

.PHONY: container-run
container-run: ## Run the container image locally (talks to dev-db via host.docker.internal)
	docker run --rm -p 8080:8080 \
		-e KURRA_DATABASE_URL="postgres://kurra:kurra@host.docker.internal:5432/kurra?sslmode=disable" \
		$(IMAGE)
