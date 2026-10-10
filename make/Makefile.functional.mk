##@ Functional (real-client ecosystem tests)

# Scripted equivalents of tests/<ecosystem>/README.md's manual
# walkthroughs — real package-manager clients (or, where a real client
# is unverified/unavailable, the README's own verified curl steps)
# driven against a running kurra, asserting a server-side cache hit via
# the admin usage API. See tests/scripts/lib.sh and tests/README.md.
#
# Requires `make setup-dev && make dev-up` already running — these
# targets don't start the stack themselves (CI's functional.yml does;
# locally, bring it up once and re-run against it as you iterate).
# test-functional-publish is the exception: publishing a tenant's own
# artifacts needs a license with the hosted-registry feature, so it needs
# `make dev-up EDITION=enterprise` instead.

# conformance-auth and conformance-cache are cross-ecosystem checks, not tied
# to one registry protocol.
FUNCTIONAL_ECOSYSTEMS := npm pypi nuget gomod cargo maven terraform apt apk composer rpm rubygems conformance-auth conformance-cache

# Terraform *provider* publish isn't implemented (see tests/terraform/README.md),
# so terraform here is modules only.
PUBLISH_ECOSYSTEMS := maven nuget pypi cargo gomod terraform composer rpm rubygems

.PHONY: test-functional
test-functional: ## Run the scripted ecosystem functional tests (cache-hit through kurra): all of them, or E=npm,pypi (names: see FUNCTIONAL_ECOSYSTEMS in make/Makefile.functional.mk). Some use curl instead of the real client — see each tests/scripts/functional-<name>.sh header
	$(call each-ecosystem,functional,$(FUNCTIONAL_ECOSYSTEMS),./tests/scripts/functional-,.sh)

PULL_ECOSYSTEMS := npm pypi nuget gomod cargo maven composer rubygems apt apk rpm

.PHONY: pull
pull: ## Warm the cache: pull a fixed set of packages per ecosystem with stock client containers against `make dev-up`. Needs KURRA_TOKEN=...; E=npm,pypi to narrow (names: PULL_ECOSYSTEMS in make/Makefile.functional.mk)
	@test -n "$(KURRA_TOKEN)" || { echo "KURRA_TOKEN is required, e.g. make pull KURRA_TOKEN=\$$(cat .dev-admin-token)" >&2; exit 2; }
	@PULL_ECOSYSTEMS="$(PULL_ECOSYSTEMS)" E="$(subst $(comma), ,$(E))" KURRA_TOKEN="$(KURRA_TOKEN)" ./tests/scripts/pull.sh

.PHONY: test-functional-publish
test-functional-publish: ## Run the scripted publish-flow tests (kurra as origin, not a mirror): all of them, or E=maven,cargo (names: see PUBLISH_ECOSYSTEMS in make/Makefile.functional.mk). Needs `make dev-up EDITION=enterprise`
	$(call each-ecosystem,functional publish,$(PUBLISH_ECOSYSTEMS),./tests/scripts/functional-,-publish.sh)
