##@ Dev login and personas (local dev only)

# The dev login server itself is `make run DEVLOGIN=1`.

# devseed registers the tenant's bucket as the host-run server reaches it.
DEVSEED_ENV = KURRA_DATABASE_URL="$(DEV_DATABASE_URL)" DEVSEED_BUCKET_NAME="$(DEV_S3_BUCKET)" \
	DEVSEED_BUCKET_ENDPOINT="$(DEV_S3_ENDPOINT)" DEVSEED_BUCKET_PUBLIC_ENDPOINT="$(DEV_S3_ENDPOINT)" \
	DEVSEED_BUCKET_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" DEVSEED_BUCKET_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	DEVSEED_BUCKET_FORCE_PATH_STYLE=true

.PHONY: devlogin-seed
devlogin-seed: ## Seed the fixed dev-login user, with a default organization, tenant, admin token (.dev-admin-token) and bucket, into an empty `make dev-deps` database for `make run DEVLOGIN=1` (idempotent)
	$(DEVSEED_ENV) go run ./cmd/devseed

.PHONY: dev-personas-seed
dev-personas-seed: ## Seed the persona users the dev persona switcher signs in as (idempotent) — needs `make dev-deps` and `make devlogin-seed`
	KURRA_DATABASE_URL="$(DEV_DATABASE_URL)" go run ./cmd/devpersonas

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
