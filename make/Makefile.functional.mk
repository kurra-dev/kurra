##@ Functional (real-client ecosystem tests)

# Scripted equivalents of tests/<ecosystem>/README.md's manual
# walkthroughs — real package-manager clients (or, where a real client
# is unverified/unavailable, the README's own verified curl steps)
# driven against a running kurra, asserting a server-side cache hit via
# the admin usage API. See tests/scripts/lib.sh and tests/README.md.
#
# Requires `make setup-dev && make dev-up` already running — these
# targets don't start the stack themselves (CI's functional.yml does;
# locally, bring it up once and re-run any target below against it as
# you iterate).

.PHONY: test-functional
test-functional: test-functional-npm test-functional-pypi test-functional-nuget test-functional-gomod test-functional-cargo test-functional-maven test-functional-docker test-functional-helm test-functional-terraform ## Run every scripted ecosystem functional test

.PHONY: test-functional-npm
test-functional-npm: ## npm install + cache-hit through kurra (tests/npm)
	./tests/scripts/functional-npm.sh

.PHONY: test-functional-pypi
test-functional-pypi: ## pip install + cache-hit through kurra (tests/pypi)
	./tests/scripts/functional-pypi.sh

.PHONY: test-functional-nuget
test-functional-nuget: ## NuGet flat-container cache-hit through kurra (tests/nuget, curl — see script header)
	./tests/scripts/functional-nuget.sh

.PHONY: test-functional-gomod
test-functional-gomod: ## Go module proxy cache-hit through kurra (tests/gomod, curl — see script header)
	./tests/scripts/functional-gomod.sh

.PHONY: test-functional-cargo
test-functional-cargo: ## Cargo sparse-index cache-hit through kurra (tests/cargo, curl — see script header)
	./tests/scripts/functional-cargo.sh

.PHONY: test-functional-maven
test-functional-maven: ## Maven artifact cache-hit through kurra (tests/maven, curl — see script header)
	./tests/scripts/functional-maven.sh

.PHONY: test-functional-docker
test-functional-docker: ## docker pull cache-hit through kurra's local throwaway registry (tests/docker)
	./tests/scripts/functional-docker.sh

.PHONY: test-functional-helm
test-functional-helm: ## helm pull (OCI) cache-hit through kurra against ghcr.io (tests/helm)
	./tests/scripts/functional-helm.sh

.PHONY: test-functional-terraform
test-functional-terraform: ## terraform init provider-archive cache-hit through kurra (tests/terraform)
	./tests/scripts/functional-terraform.sh
