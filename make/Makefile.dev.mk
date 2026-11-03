##@ Development

# What an edition needs to run in the dev stack. Only oss and enterprise have
# a compose service; saas runs as a local process (`make run EDITION=saas`).
# enterprise/make/ adds the license wiring the enterprise stack needs
# (DEV_UP_DEPS_enterprise, DEV_UP_ENV_enterprise).
DEV_UP_SERVICE_oss         := kurra
DEV_UP_SERVICE_enterprise  := kurra-ee
DEV_UP_PROFILES_oss         = --profile oss$(if $(DEV_UP_PERSONAS), --profile personas)
DEV_UP_PROFILES_enterprise := --profile enterprise
# Only the enterprise stack has a second listener (:8081, plain OCI) to wait for.
DEV_UP_READY_enterprise     = && curl -s -o /dev/null -w '%{http_code}' http://localhost:8081/v2/ 2>/dev/null | grep -qE '^(200|401)$$'

DEV_SVC = $(DEV_UP_SERVICE_$(EDITION))
DEV_NO_STACK = $(error EDITION=$(EDITION) has no dev container — run it as a local process with `make run EDITION=$(EDITION)`)

# DEV_UP_BUILD defaults to --build so a plain `make dev-up` always
# reflects local source changes. ci.yml's functional job overrides this
# to empty (`make dev-up DEV_UP_BUILD=`) after loading the exact image
# build-image already built+scanned earlier in the same run — skipping a
# second, redundant build of the same source.
DEV_UP_BUILD ?= --build

# The persona users the dev persona switcher signs in as (cmd/devpersonas) are
# seeded by default. ci.yml sets this empty: it runs a release image, which has
# no switcher, and shouldn't carry the extra tenants and users. The enterprise
# stack always seeds them.
DEV_UP_PERSONAS ?= 1

.PHONY: run
run: $(EDITION_DEPS) $(RUN_DEPS_$(EDITION)) ## Run the API server locally (writes a one-time admin token to KURRA_BOOTSTRAP_TOKEN_FILE on first run, default ./bootstrap-admin-token). Reads .env if present — see .env.example. EDITION=enterprise|saas runs that build (saas also starts its dev dependencies); DEVLOGIN=1 enables the dev-only login endpoint (see internal/devlogin) for Playwright e2e — never anything but a throwaway local environment, needs `make devlogin-seed` first
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; $(RUN_ENV_$(EDITION)) go run $(GO_TAGS_FLAG) $(MAIN_PKG)

.PHONY: bootstrap-reset
bootstrap-reset: ## Mint a fresh bootstrap-admin token if the original was lost, expired, or revoked (refuses if a real admin already exists — pass force=1 to override)
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/bootstrapreset $(if $(force),--force) $(if $(tenant-slug),--tenant-slug=$(tenant-slug))

.PHONY: dev-deps
dev-deps: ## Start the services `make run` and the live-service tests need: PostgreSQL and rustfs (the local S3-compatible backend), plus Valkey for EDITION=enterprise|saas
	$(DEV_COMPOSE) up -d postgres rustfs rustfs-init $(if $(filter-out oss,$(EDITION)),valkey)

.PHONY: dev-otel
dev-otel: ## Start a local Jaeger (docker compose) — OTLP/http receiver on :4318, trace UI on :16686; `make dev-down` stops it
	$(DEV_COMPOSE) up -d jaeger
	@echo "==> Jaeger UI: http://localhost:16686"
	@echo "    Run kurra with: KURRA_TRACING_ENABLED=true KURRA_OTEL_EXPORTER_ENDPOINT=http://localhost:4318 make run"
	@echo "    (the dev-compose kurra service instead reads these from your .env — see deploy/docker-compose.dev.yml)"

# The names the dev cert must cover: the API host, the hostname-addressed
# registries (KURRA_REGISTRY_BASE_DOMAIN in docker-compose.dev.yml) and loopback.
DEV_TLS_SAN := DNS:localhost,DNS:*.local.kurra.dev,IP:127.0.0.1

# Exit 0 when deploy/dev-tls/cert.pem exists, covers every DEV_TLS_SAN name
# and has more than a week left.
DEV_TLS_CERT_OK = [ -f deploy/dev-tls/cert.pem ] && [ -f deploy/dev-tls/key.pem ] \
	&& openssl x509 -in deploy/dev-tls/cert.pem -noout -checkend 604800 >/dev/null 2>&1 \
	&& san="$$(openssl x509 -in deploy/dev-tls/cert.pem -noout -ext subjectAltName 2>/dev/null)" \
	&& echo "$$san" | grep -q 'DNS:localhost' \
	&& echo "$$san" | grep -q 'DNS:\*\.local\.kurra\.dev' \
	&& echo "$$san" | grep -q 'IP Address:127\.0\.0\.1' \
	&& openssl x509 -in deploy/dev-tls/cert.pem -noout -ext extendedKeyUsage 2>/dev/null | grep -q 'TLS Web Server Authentication'

# Not listed in `make help`: setup-dev runs it, and CI calls it directly.
# RESET=1 throws the cert (and its macOS trust) away first. The key is
# world-readable because the container reads it through a bind mount as
# uid 10001, which on Linux keeps the host's ownership; it only ever signs
# localhost.
.PHONY: dev-tls-cert
dev-tls-cert:
	@if [ -n "$(RESET)" ]; then \
		if [ -f deploy/dev-tls/cert.pem ] && [ "$$(uname -s)" = "Darwin" ]; then \
			security remove-trusted-cert -d deploy/dev-tls/cert.pem >/dev/null 2>&1 || true; \
		fi; \
		rm -rf deploy/dev-tls; \
	fi
	@if $(DEV_TLS_CERT_OK); then \
		echo "deploy/dev-tls/cert.pem is current ($(DEV_TLS_SAN))"; \
	else \
		if [ -f deploy/dev-tls/cert.pem ]; then \
			echo "==> deploy/dev-tls/cert.pem is stale (missing names or expiring) — regenerating"; \
			if [ "$$(uname -s)" = "Darwin" ]; then \
				security remove-trusted-cert -d deploy/dev-tls/cert.pem >/dev/null 2>&1 || true; \
			fi; \
		fi; \
		mkdir -p deploy/dev-tls; \
		openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
			-keyout deploy/dev-tls/key.pem -out deploy/dev-tls/cert.pem \
			-subj "/CN=localhost" -addext "subjectAltName=$(DEV_TLS_SAN)" \
			-addext "basicConstraints=critical,CA:FALSE" \
			-addext "keyUsage=critical,digitalSignature,keyEncipherment" \
			-addext "extendedKeyUsage=serverAuth" >/dev/null 2>&1; \
		chmod 644 deploy/dev-tls/key.pem; \
		echo "==> Generated deploy/dev-tls/cert.pem ($(DEV_TLS_SAN)). Run 'make setup-dev' to trust it,"; \
		echo "    and 'make dev-restart' if the dev stack is already up."; \
	fi
	@echo "Run with: KURRA_TLS_CERT_FILE=deploy/dev-tls/cert.pem KURRA_TLS_KEY_FILE=deploy/dev-tls/key.pem make run"

.PHONY: setup-dev
setup-dev: dev-tls-cert ## Local dev setup, safe to re-run: (re)generate the TLS cert if stale (RESET=1 discards it and its trust first — restart the stack afterwards with `make dev-restart`), trust it (macOS keychain), and map host.docker.internal for the host itself
	@case "$$(uname -s)" in \
		Darwin) \
			echo "==> Trusting deploy/dev-tls/cert.pem in your login keychain (macOS 'security', SSL policy only, this one cert)"; \
			security add-trusted-cert -d -r trustRoot -p ssl -k "$${HOME}/Library/Keychains/login.keychain-db" deploy/dev-tls/cert.pem; \
			echo "==> Done."; \
			echo "    Undo the trust later with: security remove-trusted-cert -d deploy/dev-tls/cert.pem"; \
			;; \
		*) \
			echo "==> Non-macOS: trust deploy/dev-tls/cert.pem in your OS/browser trust store"; \
			echo "    manually before 'terraform login' will work — see tests/terraform/README.md."; \
			;; \
	esac
	@if ping -c 1 -q host.docker.internal >/dev/null 2>&1; then \
		echo "==> host.docker.internal already resolves here, leaving /etc/hosts alone"; \
	else \
		echo "==> Mapping host.docker.internal -> 127.0.0.1 in /etc/hosts (needs sudo)"; \
		echo "    Docker Desktop (Mac/Windows) resolves this name for containers and its"; \
		echo "    own VM — dockerd included, so 'docker pull' itself is fine — but NOT for"; \
		echo "    a plain process on the host, like 'helm pull' or 'terraform'; native"; \
		echo "    Linux Docker Engine (a Linux dev box, or GitHub Actions' ubuntu-latest CI"; \
		echo "    runners) doesn't resolve it anywhere at all, dockerd included. Either way,"; \
		echo "    a client a registry in redirect delivery mode sends to storage follows"; \
		echo "    the presigned URL to this host's own rustfs by that name. See"; \
		echo "    deploy/docker-compose.dev.yml's DEVSEED_BUCKET_PUBLIC_ENDPOINT."; \
		echo "127.0.0.1 host.docker.internal" | sudo tee -a /etc/hosts >/dev/null; \
	fi

.PHONY: dev-up
dev-up: $(DEV_UP_DEPS_$(EDITION)) ## Start the full local dev stack (docker compose up), including the web UI, and seed known fixtures and the persona users — run `make setup-dev` first. EDITION=enterprise builds the enterprise image with a freshly minted, fully-featured dev license
	@$(if $(DEV_SVC),,$(DEV_NO_STACK))
	$(DEV_UP_ENV_$(EDITION)) $(DEV_COMPOSE) $(DEV_UP_PROFILES_$(EDITION)) up -d $(DEV_UP_BUILD)
	@echo "==> Waiting for kurra's general listener (:8080, TLS — API + web UI)"
	@echo "    (first build compiles the web console into the image, can take a minute)"
	@for i in $$(seq 1 90); do \
		curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 $(DEV_UP_READY_$(EDITION)) && break; \
		sleep 1; \
	done
	@curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 || { \
		echo "$(DEV_SVC)'s :8080 listener never became healthy — check: $(DEV_COMPOSE) logs $(DEV_SVC)" >&2; exit 1; }
	@curl -sfk https://localhost:8080/dashboard/ >/dev/null 2>&1 || \
		echo "    web UI not responding at :8080/dashboard/ yet — check: $(DEV_COMPOSE) logs $(DEV_SVC)" >&2
	@echo "==> Seeding a test image into the local registry (hello-world, needs internet access once)"
	@if curl -sf http://localhost:5001/v2/library/hello-world/tags/list 2>/dev/null | grep -q latest; then \
		echo "    already seeded"; \
	else \
		docker pull hello-world:latest >/dev/null && \
		docker tag hello-world:latest localhost:5001/library/hello-world:latest && \
		docker push localhost:5001/library/hello-world:latest >/dev/null; \
	fi
	@devToken="$$(cat .dev-admin-token 2>/dev/null)"; \
	if [ -z "$$devToken" ]; then \
		echo "==> devseed didn't write .dev-admin-token — check: $(DEV_COMPOSE) logs devseed" >&2; \
		echo "    (a preserved volume from before this token file existed has no way to recover the old token;"; \
		echo "    mint a fresh one against the existing tenant via the admin API instead — see docs/openapi)"; \
		exit 1; \
	fi; \
	echo ""; \
	echo "==> Ready ($(EDITION)). Dev admin token (minted by devseed, saved to .dev-admin-token): $$devToken"; \
	echo ""; \
	echo "  Web UI: https://localhost:8080/dashboard/ (self-signed cert — trust it via 'make setup-dev' first)"; \
	echo ""; \
	echo "  The seeded tenant's bucket is kurra-dev on rustfs — console: http://localhost:9001"; \
	echo "  (kurra/kurra123). Any other tenant has no storage until an admin configures one."; \
	echo ""; \
	echo "  Docker, Helm OCI and Terraform registries are addressed by hostname:"; \
	echo "  <slug>.local.kurra.dev on :8443 (see tests/docker/README.md and"; \
	echo "  tests/terraform/README.md; the wildcard resolves to 127.0.0.1)."; \
	echo "  devseed created Docker mirror registries local-dev (the local registry"; \
	echo "  above), ghcr, quay and registry-k8s-io (real traffic), and the Helm OCI"; \
	echo "  mirror quay-charts of Quay.io:"; \
	echo ""; \
	echo "  echo '$$devToken' | docker login local-dev.local.kurra.dev:8443 -u kurra --password-stdin"; \
	echo "  docker pull local-dev.local.kurra.dev:8443/library/hello-world:latest"; \
	echo ""; \
	echo "  echo '$$devToken' | helm registry login quay-charts.local.kurra.dev:8443 -u kurra --password-stdin"; \
	echo "  helm pull oci://quay-charts.local.kurra.dev:8443/jetstack/charts/cert-manager"; \
	if [ -n "$(if $(filter enterprise,$(EDITION)),1,$(DEV_UP_PERSONAS))" ]; then \
		echo ""; \
		echo "  Persona switcher: 'make webnew-app-dev', then sign in as any role at"; \
		echo "  https://localhost:5174/dashboard/dev-signin.html (see web/README.md)"; \
	fi

.PHONY: dev-logs
dev-logs: ## Show the dev stack's kurra log (SVC= another service, N= last lines, default 200) — what CI prints when the functional job fails
	@$(if $(DEV_SVC),,$(DEV_NO_STACK))
	KURRA_DEV_LICENSE_PUBLIC_KEY= $(DEV_COMPOSE) $(DEV_UP_PROFILES_$(EDITION)) logs --no-color --tail=$(or $(N),200) $(or $(SVC),$(DEV_SVC))

.PHONY: dev-down
dev-down: ## Stop the whole local dev stack — OSS, enterprise, personas and the optional Jaeger (docker compose down — keeps volumes, so fixtures/data persist)
	KURRA_DEV_LICENSE_PUBLIC_KEY= $(DEV_COMPOSE) --profile oss --profile enterprise --profile personas down

.PHONY: dev-restart
dev-restart: ## Rebuild + restart just the kurra container (e.g. after web/ or Go changes; EDITION=enterprise for kurra-ee) — skips dev-up's fixture seeding, needs the rest of the stack already up
	@$(if $(DEV_SVC),,$(DEV_NO_STACK))
	$(DEV_UP_ENV_$(EDITION)) $(DEV_COMPOSE) up -d --build $(DEV_SVC)
	@echo "==> Waiting for $(DEV_SVC)'s :8080 listener"
	@for i in $$(seq 1 60); do \
		curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 && break; \
		sleep 1; \
	done
	@curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 || { \
		echo "$(DEV_SVC)'s :8080 listener never became healthy — check: $(DEV_COMPOSE) logs $(DEV_SVC)" >&2; exit 1; }
	@echo "==> Restarted. Web UI: https://localhost:8080/dashboard/"
