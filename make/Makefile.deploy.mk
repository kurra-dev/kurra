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

.PHONY: helm-deps
helm-deps: ## Refresh the Helm chart's vendored dependencies (charts/ and Chart.lock) from the versions pinned in Chart.yaml (needs helm and network)
	helm dependency update $(HELM_CHART)

.PHONY: helm-lint
helm-lint: ## Lint and render the Helm chart for every value set in ci/, assert ci/fail/ sets refuse to render and the termination grace period covers the whole shutdown (needs helm)
	@set -e; \
	if helm dependency list $(HELM_CHART) | awk 'NR>1 && NF && $$NF != "ok"' | grep -q .; then \
		echo "the chart's vendored dependencies are missing or do not match Chart.yaml: run 'make helm-deps'"; exit 1; \
	fi; \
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
	done; \
	echo "termination grace = preStop + accept grace + max(timeout, drain timeout + 5) + 8"; \
	for want in "default-values.yaml 318" "prestop-values.yaml 323" "drain-off-values.yaml 38"; do \
		set -- $$want; \
		got=$$(helm template kurra $(HELM_CHART) -f $(HELM_CHART)/ci/$$1 | awk '/terminationGracePeriodSeconds:/ {print $$2}'); \
		if [ "$$got" != "$$2" ]; then echo "  $$1: terminationGracePeriodSeconds $$got, want $$2"; exit 1; fi; \
	done

##@ Deploy (kubernetes)

# deploy/kind/kind.sh reads these from the environment; see deploy/kind/README.md.
KIND_CLUSTER    ?= kurra-kind
KIND_REPLICAS   ?= 2
KIND_BUILD      ?= 1
KIND_HTTPS_PORT ?= 443
KIND_ENV = KIND_CLUSTER=$(KIND_CLUSTER) KIND_REPLICAS=$(KIND_REPLICAS) KIND_BUILD=$(KIND_BUILD) KIND_HTTPS_PORT=$(KIND_HTTPS_PORT) EDITION=$(EDITION)

.PHONY: kind-up
kind-up: ## Run kurra from the Helm chart in a local kind cluster (Traefik, Postgres, rustfs), built from this tree — needs docker, kind, kubectl, helm, openssl; re-run to rebuild and upgrade. KIND_REPLICAS=n, KIND_BUILD= reuses the kurra:kind image
	$(KIND_ENV) deploy/kind/kind.sh up

.PHONY: kind-down
kind-down: ## Delete the kind cluster and deploy/kind/.work (its kubeconfig, certificate and keys)
	$(KIND_ENV) deploy/kind/kind.sh down

.PHONY: kind-status
kind-status: ## Show the kind cluster's pods and ingress, and whether kurra answers through it
	$(KIND_ENV) deploy/kind/kind.sh status
