##@ Observability

.PHONY: dev-otel
dev-otel: ## Start a local Jaeger (docker compose) — OTLP/http receiver on :4318, trace UI on :16686
	docker compose -f deploy/docker-compose.dev.yml up -d jaeger
	@echo "==> Jaeger UI: http://localhost:16686"
	@echo "    Run kurra with: KURRA_TRACING_ENABLED=true KURRA_OTEL_EXPORTER_ENDPOINT=http://localhost:4318 make run"
	@echo "    (the dev-compose kurra service instead reads these from your .env — see deploy/docker-compose.dev.yml)"

.PHONY: dev-otel-down
dev-otel-down: ## Stop the local Jaeger
	docker compose -f deploy/docker-compose.dev.yml stop jaeger
