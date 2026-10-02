##@ Client matrix (real clients in containers)

# Phase 0 regressions driven by real clients (mvn, gradle, dotnet, go,
# crane, terraform, npm, ...) in containers against the running dev
# stack. Containers and networks are named kurra-matrix-* and removed on
# exit. Needs `make dev-up-ee` (or the equivalent compose stack) already
# running; nothing here starts, resets or restarts it. See
# tests/scripts/matrix/lib.sh and tests/README.md.

.PHONY: test-clients
test-clients: test-clients-smoke ## Run the whole real-client matrix against the running dev stack

.PHONY: test-clients-smoke
test-clients-smoke: ## Matrix harness self-check (container reaches the stack over TLS, token works)
	./tests/scripts/matrix/smoke.sh
