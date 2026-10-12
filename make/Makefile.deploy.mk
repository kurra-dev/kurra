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

HELM_CHART := deploy/helm/kurra

.PHONY: helm-lint
helm-lint: ## Lint and render the Helm chart for every value set in ci/, and assert ci/fail/ sets refuse to render (needs helm)
	@set -e; \
	for f in $(HELM_CHART)/ci/*.yaml; do \
		echo "helm lint+template: $$f"; \
		helm lint $(HELM_CHART) -f $$f >/dev/null; \
		helm template kurra $(HELM_CHART) -f $$f >/dev/null; \
	done; \
	for f in $(HELM_CHART)/ci/fail/*.yaml; do \
		echo "helm template must fail: $$f"; \
		if helm template kurra $(HELM_CHART) -f $$f >/dev/null 2>&1; then \
			echo "  rendered, but should have failed"; exit 1; \
		fi; \
	done
