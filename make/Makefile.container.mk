##@ Container

.PHONY: container-build
container-build: ## Build the cachegate container image
	docker build -f deploy/Dockerfile -t $(IMAGE) .

.PHONY: container-run
container-run: ## Run the container image locally (talks to dev-db via host.docker.internal)
	docker run --rm -p 8080:8080 \
		-e CACHEGATE_DATABASE_URL="postgres://cachegate:cachegate@host.docker.internal:5432/cachegate?sslmode=disable" \
		$(IMAGE)
