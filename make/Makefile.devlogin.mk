##@ Dev login and personas (local dev only)

# The dev login server itself is `make run DEVLOGIN=1`.

.PHONY: devlogin-seed
devlogin-seed: ## Seed the fixed dev-login user (idempotent) — needs `make dev-deps` up first
	go run ./cmd/devseed

.PHONY: dev-personas-seed
dev-personas-seed: ## Re-seed the persona users (dev-up already does) after editing cmd/devpersonas — idempotent, needs the dev stack up
	$(DEV_COMPOSE) --profile oss --profile personas run --rm --no-deps devpersonas

.PHONY: check-no-devlogin
check-no-devlogin: $(EDITION_DEPS) ## Fail if the dev login/persona code is reachable from the EDITION's default build (no DEVLOGIN) or the built web app
	@if go list -deps $(if $(GO_TAGS_$(EDITION)),-tags $(GO_TAGS_$(EDITION))) $(MAIN_PKG) | grep -q 'kurra/internal/devlogin'; then \
		echo "internal/devlogin is linked into a default $(EDITION) build" >&2; exit 1; fi
	@if [ -d web/dist-app/assets ] && grep -rlE 'oauth/devlogin' web/dist-app/assets >/dev/null 2>&1; then \
		echo "persona switcher code found in web/dist-app" >&2; exit 1; fi
	@echo "ok: no dev login code in default builds"

.PHONY: check-no-enterprise
check-no-enterprise: ## Fail if any enterprise/ package is linked into the open-source binary
	@if go list -deps ./cmd/kurra | grep -q 'kurra/enterprise'; then \
		echo "enterprise code is linked into the open-source build:" >&2; \
		go list -deps ./cmd/kurra | grep 'kurra/enterprise' >&2; exit 1; fi
	@echo "ok: no enterprise code in the open-source build"
