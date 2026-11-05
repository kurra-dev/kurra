##@ Deploy

HELM_CHART := deploy/helm/kurra

.PHONY: helm-deps
helm-deps: ## Refresh the Helm chart's vendored dependencies (charts/ and Chart.lock) from the versions pinned in Chart.yaml (needs helm and network)
	helm dependency update $(HELM_CHART)

.PHONY: helm-package
helm-package: ## Package the Helm chart into bin/ as a release: VERSION=vX.Y.Z sets the chart version (X.Y.Z) and the appVersion, so the image tag defaults to vX.Y.Z (needs helm)
	helm package $(HELM_CHART) --version $(patsubst v%,%,$(VERSION)) --app-version $(VERSION) -d $(BIN_DIR)

.PHONY: release-snapshot
release-snapshot: webnew-app-build ## Run the release locally with GoReleaser without publishing: binaries and archives into dist/, one kurra-release:<version>-<arch> image per platform (needs goreleaser, docker buildx, npm)
	KURRA_RELEASE_LATEST=false KURRA_STAGING_IMAGE=kurra-release goreleaser release --snapshot --clean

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

