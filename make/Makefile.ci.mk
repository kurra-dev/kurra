##@ CI

# vendor/ is third-party code we don't own; .claude/worktrees/ holds other
# agents' checkouts of this same repo — neither belongs to "the codebase"
# gofmt should touch.
GOFMT_FILES = find . \( -name vendor -o -path '*/.claude/worktrees' \) -prune -o -name '*.go' -print

.PHONY: fmt
fmt: ## Format the codebase in place
	gofmt -l -w $$($(GOFMT_FILES))

.PHONY: fmt-check
fmt-check: ## Fail if any file needs gofmt (no changes made — what CI runs)
	@unformatted="$$(gofmt -l $$($(GOFMT_FILES)))"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt needed on:"; echo "$$unformatted"; exit 1; \
	fi

.PHONY: vet
vet: $(EDITION_DEPS) ## Run go vet (EDITION=enterprise|saas vets with that edition's build tags)
	go vet $(GO_TAGS_FLAG) ./...

.PHONY: lint
lint: $(EDITION_DEPS) ## Run golangci-lint (requires it installed: https://golangci-lint.run); EDITION=enterprise|saas lints with that edition's build tags
	golangci-lint run $(LINT_TAGS_FLAG) ./...

# The packages that serve a package request and decide what may be cached.
# internal/api is deliberately not a root: it reads internal/kev to display
# advisories, and most hosted registries import it.
KEV_PROXY_ROOTS := ./internal/cache ./internal/registry/... ./internal/ociregistry ./internal/policy

.PHONY: check-kev-not-in-proxy-path
check-kev-not-in-proxy-path: ## Fail if the proxy path reads the KEV catalogue (it is display-only; blocking on it would be a designed change)
	@if go list -deps $(KEV_PROXY_ROOTS) | grep -q 'kurra/internal/kev'; then \
		echo "the proxy path depends on internal/kev:" >&2; \
		go list -deps $(KEV_PROXY_ROOTS) | grep 'kurra/internal/kev' >&2; exit 1; fi
	@if go list -f '{{join .Imports "\n"}}' ./internal/*hosted | grep -qx 'github.com/kurra-dev/kurra/internal/kev'; then \
		echo "a hosted registry imports internal/kev" >&2; exit 1; fi
	@echo "ok: the proxy path does not read the KEV catalogue"

# What each edition checks on top of fmt-check, vet and lint. The
# enterprise additions live in enterprise/make/, which only exists where the
# submodule is checked out.
CI_EXTRA_oss := check-no-devlogin check-no-enterprise check-kev-not-in-proxy-path
# += because the enterprise makefile, included first, may already set these.
CI_EXTRA_enterprise += check-no-devlogin check-kev-not-in-proxy-path
CI_EXTRA_saas       += check-no-devlogin check-kev-not-in-proxy-path
CI_CHECKS     = fmt-check vet lint check-workflows $(CI_EXTRA_$(EDITION))

.PHONY: check-workflows
check-workflows: ## Fail if a workflow uses an action without a full commit SHA; lint workflows with actionlint when installed
	@bad="$$(grep -rnE '^[[:space:]]*-?[[:space:]]*uses:[[:space:]]' .github --include='*.yml' --include='*.yaml' \
		| grep -vE 'uses:[[:space:]]+\./' \
		| grep -vE 'uses:[[:space:]]+[^@ ]+@[0-9a-f]{40}([[:space:]]|$$)' || true)"; \
	if [ -n "$$bad" ]; then echo "actions not pinned to a full commit SHA:"; echo "$$bad"; exit 1; fi
	@if command -v actionlint >/dev/null 2>&1; then actionlint .github/workflows/*.yml; \
	else echo "actionlint not installed, skipped"; fi

.PHONY: ci
ci: $(CI_CHECKS) test ## Run the checks CI runs. EDITION=enterprise adds openapi-check (needs the enterprise/ submodule)

.PHONY: ci-full
ci-full: $(CI_CHECKS) test-full ## ci, but the tests run against live Postgres/rustfs (and Valkey for EDITION=enterprise|saas) instead of self-skipping (needs `make dev-deps`, or ci.yml's own service containers, already up)
