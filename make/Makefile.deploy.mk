##@ Deploy

HELM_CHART := deploy/helm/kurra

.PHONY: config-example
config-example: ## Regenerate deploy/kurra.example.yaml, the reference config file (what `kurra config example` prints for the OSS build), from internal/config's settings registry (go test checks it is current)
	go test ./internal/config -run '^TestExampleFile$$' -update -count=1

.PHONY: helm-deps
helm-deps: ## Refresh the Helm chart's vendored dependencies (charts/ and Chart.lock) from the versions pinned in Chart.yaml (needs helm and network)
	helm dependency update $(HELM_CHART)

.PHONY: helm-package
helm-package: ## Package the Helm chart into bin/ as a release: VERSION=vX.Y.Z sets the chart version (X.Y.Z) and the appVersion, so the image tag defaults to vX.Y.Z (needs helm)
	helm package $(HELM_CHART) --version $(patsubst v%,%,$(VERSION)) --app-version $(VERSION) -d $(BIN_DIR)

# The GoReleaser arguments an edition's release runs with; an edition with
# none set has no release. enterprise/make/ sets its own.
RELEASE_ARGS_oss := --config .goreleaser.yaml

.PHONY: release-snapshot
release-snapshot: webnew-app-build $(EDITION_DEPS) ## Run the release locally with GoReleaser without publishing: what it builds into dist/, one kurra-release[-<edition>]:<version>-<arch> image per platform (needs goreleaser, docker buildx, npm)
	@$(if $(RELEASE_ARGS_$(EDITION)),:,echo "EDITION=$(EDITION) has no release"; exit 1)
	KURRA_RELEASE_LATEST=false KURRA_STAGING_IMAGE=kurra-release$(if $(filter-out oss,$(EDITION)),-$(EDITION)) \
		goreleaser release --snapshot --clean $(RELEASE_ARGS_$(EDITION))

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

