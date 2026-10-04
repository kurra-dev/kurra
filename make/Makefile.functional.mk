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
# you iterate). The `*-publish` targets further down are the exception:
# publishing a tenant's own artifacts is enterprise-only, so they need
# `make dev-up-ee` instead — see their own section's comment below.

.PHONY: test-functional
test-functional: test-functional-npm test-functional-pypi test-functional-nuget test-functional-gomod test-functional-cargo test-functional-maven test-functional-docker test-functional-helm test-functional-terraform test-functional-apt test-functional-composer test-functional-rpm test-functional-rubygems test-functional-conformance ## Run every scripted ecosystem functional test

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

.PHONY: test-functional-apt
test-functional-apt: ## apt (Debian repo format) cache-hit through kurra, plus mirror registry create and remove (tests/apt, curl — see script header)
	./tests/scripts/functional-apt.sh

.PHONY: test-functional-composer
test-functional-composer: ## Composer p2 metadata + dist cache-hit through kurra, plus mirror registry admin CRUD (tests/composer, curl — see script header)
	./tests/scripts/functional-composer.sh

.PHONY: test-functional-rpm
test-functional-rpm: ## yum/RPM repodata + package cache-hit through kurra, plus mirror registry admin CRUD (tests/rpm, curl — see script header)
	./tests/scripts/functional-rpm.sh

.PHONY: test-functional-rubygems
test-functional-rubygems: ## RubyGems compact index + .gem cache-hit through kurra (tests/rubygems, curl — see script header)
	./tests/scripts/functional-rubygems.sh

# Cross-ecosystem conformance checks — not tied to one registry protocol,
# so kept separate from the per-ecosystem targets above.

.PHONY: test-functional-conformance
test-functional-conformance: test-functional-conformance-auth test-functional-conformance-cache ## Run every cross-ecosystem conformance test

.PHONY: test-functional-conformance-auth
test-functional-conformance-auth: ## Unauthenticated pulls get 401 across bearer/Basic/OCI-challenge auth shapes (curl — see script header)
	./tests/scripts/functional-conformance-auth.sh

.PHONY: test-functional-conformance-cache
test-functional-conformance-cache: ## Cold miss doesn't move cache_hit_count, repeat request moves it by exactly one (curl — see script header)
	./tests/scripts/functional-conformance-cache.sh

# Publish-flow tests — a tenant's own artifacts, kurra as origin rather
# than a mirror. Enterprise-only (entitlement.FeaturePrivateRegistry):
# needs `make dev-up-ee` running (not the OSS `make dev-up` the targets
# above use), so these are a separate aggregate, not part of plain
# `test-functional`. Terraform *provider* publish isn't implemented (see
# tests/terraform/README.md), so there's no functional-terraform-publish
# provider counterpart — modules only.

.PHONY: test-functional-publish
test-functional-publish: test-functional-maven-publish test-functional-nuget-publish test-functional-pypi-publish test-functional-cargo-publish test-functional-gomod-publish test-functional-terraform-publish test-functional-composer-publish test-functional-rpm-publish test-functional-rubygems-publish ## Run every scripted ecosystem publish-flow test (needs make dev-up-ee)

.PHONY: test-functional-maven-publish
test-functional-maven-publish: ## mvn deploy-shaped publish flow through kurra (tests/maven, curl — see script header)
	./tests/scripts/functional-maven-publish.sh

.PHONY: test-functional-nuget-publish
test-functional-nuget-publish: ## nuget push-shaped publish flow through kurra (tests/nuget, curl — see script header)
	./tests/scripts/functional-nuget-publish.sh

.PHONY: test-functional-pypi-publish
test-functional-pypi-publish: ## twine upload-shaped publish flow through kurra (tests/pypi, curl — see script header)
	./tests/scripts/functional-pypi-publish.sh

.PHONY: test-functional-cargo-publish
test-functional-cargo-publish: ## cargo publish/yank-shaped publish flow through kurra (tests/cargo, curl — see script header)
	./tests/scripts/functional-cargo-publish.sh

.PHONY: test-functional-gomod-publish
test-functional-gomod-publish: ## Go module admin-API publish flow through kurra (tests/gomod, curl — see script header)
	./tests/scripts/functional-gomod-publish.sh

.PHONY: test-functional-terraform-publish
test-functional-terraform-publish: ## Terraform module admin-API publish flow through kurra (tests/terraform, curl — see script header)
	./tests/scripts/functional-terraform-publish.sh

.PHONY: test-functional-composer-publish
test-functional-composer-publish: ## Composer hosted-registry admin-API publish flow through kurra (tests/composer, curl — see script header)
	./tests/scripts/functional-composer-publish.sh

.PHONY: test-functional-rpm-publish
test-functional-rpm-publish: ## RPM hosted-registry admin-API publish flow through kurra (tests/rpm, curl — see script header)
	./tests/scripts/functional-rpm-publish.sh

.PHONY: test-functional-rubygems-publish
test-functional-rubygems-publish: ## gem push/yank-shaped publish flow through kurra (tests/rubygems, curl — see script header)
	./tests/scripts/functional-rubygems-publish.sh
