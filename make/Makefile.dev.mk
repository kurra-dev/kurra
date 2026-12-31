##@ Development

# The dev stack is the kind cluster deploy/kind/kind.sh runs (see
# deploy/kind/README.md): Traefik, Postgres, rustfs and Valkey beside kurra
# from the Helm chart, reached at https://kurra.local.kurra.dev. `make
# dev-deps` brings up the dependencies alone, on the host ports the DEV_*
# defaults of the root Makefile name, for `make run` and `make test-full`.
# `make dev-up EDITION=enterprise` mints a dev license (enterprise/make) and
# runs the enterprise build on it; saas runs as a local process
# (`make run EDITION=saas`).

.PHONY: run
run: $(EDITION_DEPS) $(RUN_DEPS_$(EDITION)) ## Run the API server locally (writes a one-time admin token to KURRA_BOOTSTRAP_TOKEN_FILE on first run, default ./bootstrap-admin-token). Reads .env if present — see .env.example. EDITION=enterprise|saas runs that build (saas also starts its dev dependencies); DEVLOGIN=1 enables the dev-only login endpoint (see internal/devlogin) for Playwright e2e — never anything but a throwaway local environment, needs `make devlogin-seed` first
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; $(RUN_ENV_$(EDITION)) go run $(GO_TAGS_FLAG) $(MAIN_PKG)

.PHONY: bootstrap-reset
bootstrap-reset: ## Mint a fresh bootstrap-admin token if the original was lost, expired, or revoked (refuses if a real admin already exists — pass force=1 to override)
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; go run ./cmd/bootstrapreset $(if $(force),--force) $(if $(tenant-slug),--tenant-slug=$(tenant-slug))

.PHONY: dev-deps
dev-deps: ## Start the services `make run` and the live-service tests need, in the kind cluster on host ports: PostgreSQL (:5432), rustfs (:9000, bucket kurra-dev) and Valkey (:6379)
	$(KIND_ENV) deploy/kind/kind.sh deps

.PHONY: dev-up
dev-up: $(EDITION_DEPS) $(DEV_UP_DEPS_$(EDITION)) ## Start the full local dev stack in kind: build the image from this tree, install the Helm chart behind Traefik, mint the dev admin token into .dev-admin-token and register the bootstrap tenant's bucket. Re-run to rebuild and roll; KIND_BUILD= reuses the kurra:kind image, KIND_REPLICAS=n; EDITION=enterprise builds the enterprise image with a freshly minted dev license. Needs docker, kind, kubectl, helm, openssl, jq
	$(KIND_ENV) deploy/kind/kind.sh up

.PHONY: dev-down
dev-down: ## Delete the kind cluster, deploy/kind/.work (its kubeconfig, certificate, keys and token) and .dev-admin-token when it holds that token; the data goes with it
	$(KIND_ENV) deploy/kind/kind.sh down

.PHONY: dev-status
dev-status: ## Show the dev stack's pods and ingress, and whether kurra answers through it
	$(KIND_ENV) deploy/kind/kind.sh status

.PHONY: dev-logs
dev-logs: ## Show the dev stack's kurra log (SVC=traefik|postgres|rustfs|valkey for another service, N= last lines, default 200) — what CI prints when the functional job fails
	$(KIND_ENV) deploy/kind/kind.sh logs $(or $(SVC),kurra) $(or $(N),200)

.PHONY: dev-token
dev-token: ## Mint the dev admin token into .dev-admin-token again (dev-up does this; a token lasts 24h)
	$(KIND_ENV) deploy/kind/kind.sh token

# The names the matrix stack's certificate must cover (tests/scripts/matrix):
# the API host, the hostname-addressed registries and loopback.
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

# Not listed in `make help`: the enterprise CI calls it.
# RESET=1 throws the cert (and its macOS trust) away first. The key is
# world-readable because containers read it through a bind mount as another
# user, which on Linux keeps the host's ownership; it only ever signs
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
		echo "==> Generated deploy/dev-tls/cert.pem ($(DEV_TLS_SAN))"; \
	fi
	@echo "Run with: KURRA_TLS_CERT_FILE=deploy/dev-tls/cert.pem KURRA_TLS_KEY_FILE=deploy/dev-tls/key.pem make run"

.PHONY: setup-dev
setup-dev: ## Trust the dev stack's certificate (deploy/kind/.work/tls.crt, made by `make dev-up`) in the macOS login keychain, so browsers, docker, helm and terraform accept https://kurra.local.kurra.dev and the hostname-addressed registries; safe to re-run
	@test -s deploy/kind/.work/tls.crt || { echo "no deploy/kind/.work/tls.crt yet: run 'make dev-up' first" >&2; exit 1; }
	@case "$$(uname -s)" in \
		Darwin) \
			echo "==> Trusting deploy/kind/.work/tls.crt in your login keychain (macOS 'security', SSL policy only, this one cert)"; \
			security add-trusted-cert -d -r trustRoot -p ssl -k "$${HOME}/Library/Keychains/login.keychain-db" deploy/kind/.work/tls.crt; \
			echo "==> Done. Undo it later with: security remove-trusted-cert -d deploy/kind/.work/tls.crt"; \
			;; \
		*) \
			echo "==> Non-macOS: trust deploy/kind/.work/tls.crt in your OS trust store, for example"; \
			echo "    sudo cp deploy/kind/.work/tls.crt /usr/local/share/ca-certificates/kurra-dev.crt && sudo update-ca-certificates"; \
			;; \
	esac

## The reputation check's popular-name snapshots (internal/typosquat/data) are
## generated from each registry's own ranking; the files are reviewed and
## committed, so this rewrites them and the diff is what gets reviewed.
## E= picks ecosystems (default: all with a source); MEASURE=1 writes nothing
## and reports how many of the next ranks the check would flag instead.
POPULAR_NAMES_E := $(if $(E),$(E),all)
.PHONY: popular-names
popular-names: ## Regenerate the popular-package-name snapshots the reputation check ships with (E=cargo,composer; MEASURE=1 to report the false-positive rate and write nothing)
	@for eco in $$(echo "$(POPULAR_NAMES_E)" | tr ',' ' '); do \
		go run ./cmd/popularnames -ecosystem $$eco $(if $(MEASURE),-measure -cache $${TMPDIR:-/tmp}/kurra-popular-names) || exit 1; \
	done
