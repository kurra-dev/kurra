##@ Development

.PHONY: run
run: ## Run the API server locally (writes a one-time admin token to KURRA_BOOTSTRAP_TOKEN_FILE on first run, default ./bootstrap-admin-token). Reads .env if present — see .env.example
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/kurra

.PHONY: bootstrap-reset
bootstrap-reset: ## Mint a fresh bootstrap-admin token if the original was lost, expired, or revoked (refuses if a real admin already exists — pass force=1 to override)
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/bootstrapreset $(if $(force),--force) $(if $(tenant-slug),--tenant-slug=$(tenant-slug))

.PHONY: dev-db
dev-db: ## Start local PostgreSQL (docker compose)
	docker compose -f deploy/docker-compose.dev.yml up -d postgres

.PHONY: dev-db-down
dev-db-down: ## Stop local PostgreSQL
	docker compose -f deploy/docker-compose.dev.yml stop postgres

.PHONY: dev-rustfs
dev-rustfs: ## Start local rustfs (docker compose) — internal/storage/s3's local S3-compatible backend
	docker compose -f deploy/docker-compose.dev.yml up -d rustfs rustfs-init

.PHONY: dev-rustfs-down
dev-rustfs-down: ## Stop local rustfs
	docker compose -f deploy/docker-compose.dev.yml stop rustfs

.PHONY: dev-valkey
dev-valkey: ## Start local Valkey (docker compose) — backs enterprise/*/valkey's KURRA_TEST_VALKEY_ADDR-gated live tests
	docker compose -f deploy/docker-compose.dev.yml up -d valkey

.PHONY: dev-valkey-down
dev-valkey-down: ## Stop local Valkey
	docker compose -f deploy/docker-compose.dev.yml stop valkey

.PHONY: dev-tls-cert
dev-tls-cert: ## Generate a self-signed cert for local TLS testing (deploy/dev-tls/) — no-op if one already exists
	@if [ -f deploy/dev-tls/cert.pem ]; then \
		echo "deploy/dev-tls/cert.pem already exists — remove deploy/dev-tls/ first to regenerate"; \
	else \
		mkdir -p deploy/dev-tls; \
		openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
			-keyout deploy/dev-tls/key.pem -out deploy/dev-tls/cert.pem \
			-subj "/CN=localhost" -addext "subjectAltName=DNS:localhost,DNS:*.kurra.test,IP:127.0.0.1"; \
	fi
	@echo "Run with: KURRA_TLS_CERT_FILE=deploy/dev-tls/cert.pem KURRA_TLS_KEY_FILE=deploy/dev-tls/key.pem make run"

.PHONY: setup-dev
setup-dev: dev-tls-cert ## One-time local dev setup: trust the TLS cert `make dev-up` serves kurra with, and map host.docker.internal for the host itself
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
		echo "    a real client that gets redirected here follows kurra's cache-hit"; \
		echo "    redirect straight to this host's own rustfs by that name. See"; \
		echo "    deploy/docker-compose.dev.yml's KURRA_S3_ENDPOINT comment."; \
		echo "127.0.0.1 host.docker.internal" | sudo tee -a /etc/hosts >/dev/null; \
	fi

# DEV_UP_BUILD defaults to --build so a plain `make dev-up` always
# reflects local source changes. ci.yml's functional job overrides this
# to empty (`make dev-up DEV_UP_BUILD=`) after loading the exact image
# build-image already built+scanned earlier in the same run — skipping a
# second, redundant build of the same source.
DEV_UP_BUILD ?= --build

.PHONY: dev-up
dev-up: ## Start the full local dev stack (docker compose up), including the web UI, and seed known fixtures — run `make setup-dev` first
	docker compose -f deploy/docker-compose.dev.yml --profile oss up -d $(DEV_UP_BUILD)
	@echo "==> Waiting for kurra's general (:8080, TLS — API + web UI) and OCI (:8081) listeners"
	@echo "    (first build compiles the web console into the image, can take a minute)"
	@for i in $$(seq 1 90); do \
		curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 && curl -s -o /dev/null -w '%{http_code}' http://localhost:8081/v2/ 2>/dev/null | grep -qE '^(200|401)$$' && break; \
		sleep 1; \
	done
	@curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 || { \
		echo "kurra's :8080 listener never became healthy — check: docker compose -f deploy/docker-compose.dev.yml logs kurra" >&2; exit 1; }
	@curl -sfk https://localhost:8080/dashboard/ >/dev/null 2>&1 || \
		echo "    web UI not responding at :8080/dashboard/ yet — check: docker compose -f deploy/docker-compose.dev.yml logs kurra" >&2
	@curl -sfk https://localhost:8080/dashboard-new/ >/dev/null 2>&1 || \
		echo "    new web UI not responding at :8080/dashboard-new/ yet — check: docker compose -f deploy/docker-compose.dev.yml logs kurra" >&2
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
		echo "==> devseed didn't write .dev-admin-token — check: docker compose -f deploy/docker-compose.dev.yml logs devseed" >&2; \
		echo "    (a preserved volume from before this token file existed has no way to recover the old token;"; \
		echo "    mint a fresh one against the existing tenant via the admin API instead — see contributing/api.md)"; \
		exit 1; \
	fi; \
	echo ""; \
	echo "==> Ready. Dev admin token (minted by devseed, saved to .dev-admin-token): $$devToken"; \
	echo ""; \
	echo "  Web UI: https://localhost:8080/dashboard/ (self-signed cert — trust it via 'make setup-dev' first)"; \
	echo ""; \
	echo "  Blob storage is rustfs — console: http://localhost:9001 (kurra/kurra123),"; \
	echo "  bucket: kurra-dev. A cached artifact (any ecosystem, not just OCI) lands there."; \
	echo ""; \
	echo "  Terraform registries are addressed by hostname: <slug>.kurra.test on :8443 (see tests/terraform/README.md)"; \
	echo ""; \
	echo "  cd tests/docker && echo '$$devToken' | docker login localhost:8081 -u kurra --password-stdin"; \
	echo "  docker pull localhost:8081/library/hello-world:latest"; \
	echo ""; \
	echo "  devseed also seeded upstreams for Docker Hub/GHCR/Quay/registry.k8s.io"; \
	echo "  (real traffic, not the local registry above), each on its own"; \
	echo "  *.local.kurra.dev hostname — real DNS we own, wildcarded to 127.0.0.1,"; \
	echo "  so it resolves the same from your shell and from Docker Desktop's own"; \
	echo "  VM (unlike /etc/hosts, which the VM's dockerd never sees). No extra"; \
	echo "  setup needed:"; \
	echo ""; \
	echo "  echo '$$devToken' | docker login dockerhub.local.kurra.dev:8081 -u kurra --password-stdin"; \
	echo "  docker pull dockerhub.local.kurra.dev:8081/library/alpine:latest"

.PHONY: dev-down
dev-down: ## Stop the full local dev stack (docker compose down — keeps volumes, so fixtures/data persist)
	docker compose -f deploy/docker-compose.dev.yml --profile oss down

.PHONY: dev-restart
dev-restart: ## Rebuild + restart just the kurra container (e.g. after web/ or Go changes) — skips dev-up's fixture seeding, needs the rest of the stack already up
	docker compose -f deploy/docker-compose.dev.yml up -d --build kurra
	@echo "==> Waiting for kurra's :8080 listener"
	@for i in $$(seq 1 60); do \
		curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 && break; \
		sleep 1; \
	done
	@curl -sfk https://localhost:8080/healthz >/dev/null 2>&1 || { \
		echo "kurra's :8080 listener never became healthy — check: docker compose -f deploy/docker-compose.dev.yml logs kurra" >&2; exit 1; }
	@echo "==> Restarted. Web UI: https://localhost:8080/dashboard/"
