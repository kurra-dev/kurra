##@ Development

.PHONY: run
run: ## Run the API server locally (prints a one-time admin token on first run)
	go run ./cmd/cachegate

.PHONY: dev-db
dev-db: ## Start local PostgreSQL (docker compose)
	docker compose -f deploy/docker-compose.dev.yml up -d postgres

.PHONY: dev-db-down
dev-db-down: ## Stop local PostgreSQL
	docker compose -f deploy/docker-compose.dev.yml stop postgres

.PHONY: dev-valkey
dev-valkey: ## Start local Valkey (docker compose) — internal/ratelimit/valkey's distributed backend
	docker compose -f deploy/docker-compose.dev.yml up -d valkey

.PHONY: dev-valkey-down
dev-valkey-down: ## Stop local Valkey
	docker compose -f deploy/docker-compose.dev.yml stop valkey

.PHONY: dev-minio
dev-minio: ## Start local minio (docker compose) — internal/storage/s3's local S3-compatible backend
	docker compose -f deploy/docker-compose.dev.yml up -d minio minio-init

.PHONY: dev-minio-down
dev-minio-down: ## Stop local minio
	docker compose -f deploy/docker-compose.dev.yml stop minio

.PHONY: dev-tls-cert
dev-tls-cert: ## Generate a self-signed cert for local TLS testing (deploy/dev-tls/)
	@mkdir -p deploy/dev-tls
	openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
		-keyout deploy/dev-tls/key.pem -out deploy/dev-tls/cert.pem \
		-subj "/CN=localhost" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1"
	@echo "Run with: CACHEGATE_TLS_CERT_FILE=deploy/dev-tls/cert.pem CACHEGATE_TLS_KEY_FILE=deploy/dev-tls/key.pem make run"
