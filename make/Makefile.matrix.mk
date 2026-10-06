##@ Client matrix (real clients in containers)

# Regression checks driven by real clients (mvn, gradle, dotnet, go,
# crane, skopeo, docker, terraform, npm, pip, twine, uv, cargo, gem, bundler, composer, dnf, yum, apt, apk, ...) in containers. Containers and networks are
# named kurra-matrix-* and removed on exit. By default the matrix runs
# against an isolated stack built from the committed tree
# (tests/scripts/matrix/stack.sh); MX_STACK=dev runs it against the
# already-running `make dev-up-ee` stack instead (which may be older than
# the branch). Nothing here starts, resets or restarts the dev stack.
# See tests/scripts/matrix/lib.sh and tests/README.md.

MX_CLIENT_TARGETS := test-clients-smoke test-clients-maven test-clients-nuget test-clients-oci test-clients-helm test-clients-helm-mirror test-clients-terraform test-clients-npm test-clients-pypi test-clients-cargo test-clients-rubygems test-clients-gomod test-clients-composer test-clients-rpm test-clients-apt test-clients-apk test-clients-delivery

.PHONY: test-clients
test-clients: ## Build the isolated stack, run the whole real-client matrix, tear the stack down
	@./tests/scripts/matrix/stack.sh up
	@rc=0; $(MAKE) --no-print-directory test-clients-run || rc=$$?; ./tests/scripts/matrix/stack.sh down; exit $$rc

.PHONY: test-clients-run
test-clients-run: $(MX_CLIENT_TARGETS)

.PHONY: test-clients-stack-up
test-clients-stack-up: ## Build and start the isolated matrix stack (kurra-matrix-*; API :18080)
	./tests/scripts/matrix/stack.sh up

.PHONY: test-clients-stack-down
test-clients-stack-down: ## Remove the isolated matrix stack
	./tests/scripts/matrix/stack.sh down

.PHONY: test-clients-smoke
test-clients-smoke: ## Matrix harness self-check (container reaches the stack over TLS, token works)
	./tests/scripts/matrix/smoke.sh

.PHONY: test-clients-maven
test-clients-maven: ## Maven 3.9 + Gradle 8: hosted deploy/publish/resolve/remove/restore, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/maven.sh

.PHONY: test-clients-nuget
test-clients-nuget: ## dotnet 8: hosted push/restore/unlist/deprecate/remove/restore, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/nuget.sh

.PHONY: test-clients-oci
test-clients-oci: ## crane, skopeo, docker (classic + containerd stores), OCI conformance suite: hosted push/pull/removal/restore per registry hostname, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/oci.sh

.PHONY: test-clients-helm
test-clients-helm: ## Helm 4 + 3: hosted push/pull oci:// and repo add/update/pull per registry, ChartMuseum upload, immutable versions, provenance, strict mode, remove/restore, oversize 413
	./tests/scripts/matrix/helm.sh

.PHONY: test-clients-helm-mirror
test-clients-helm-mirror: ## Helm 4 + 3: classic mirrors of an index.yaml repository: repo add/update/search/pull, cache, upstream credential, digest check, pruned versions, reserved charts, stale index
	./tests/scripts/matrix/helm-mirror.sh

.PHONY: test-clients-terraform
test-clients-terraform: ## terraform + OpenTofu: hosted module/provider install on registry hostnames, strict mode, duplicates, remove/restore, mirror credential and reserved namespaces, oversize 413
	./tests/scripts/matrix/terraform.sh

.PHONY: test-clients-npm
test-clients-npm: ## npm 10 + 11: hosted publish/install/unpublish/restore, strict mode, mirror deny, oversize 413
	./tests/scripts/matrix/npm.sh

.PHONY: test-clients-pypi
test-clients-pypi: ## pip (current + 22.1), twine, uv, Poetry: hosted upload/install/yank/remove, strict mode, mirror credential and deny
	./tests/scripts/matrix/pypi.sh

.PHONY: test-clients-cargo
test-clients-cargo: ## cargo: hosted publish/add/build/yank/remove/restore, rename round trip, strict mode, mirror credential and deny
	./tests/scripts/matrix/cargo.sh

.PHONY: test-clients-rubygems
test-clients-rubygems: ## gem + Bundler: hosted push/install/yank/remove/restore, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/rubygems.sh

.PHONY: test-clients-gomod
test-clients-gomod: ## go (two versions): hosted upload/get/retract/remove/restore, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/gomod.sh

.PHONY: test-clients-composer
test-clients-composer: ## composer 2: hosted upload/install/abandoned/remove/restore, dev supersede, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/composer.sh

.PHONY: test-clients-rpm
test-clients-rpm: ## dnf5 (fedora) + dnf4/yum (rockylinux 9): hosted upload/install/upgrade/remove/restore, tenant signing, strict mode, mirror credential and deny, oversize 413
	./tests/scripts/matrix/rpm.sh

.PHONY: test-clients-apt
test-clients-apt: ## apt of Debian 12 and 13: hosted upload/signed-by/by-hash/Valid-Until/pool Range, remove/restore/purge, tenant signing, strict mode, public-name override, mirrors (credential, flat, deny and pin), oversize 413
	./tests/scripts/matrix/apt.sh

.PHONY: test-clients-apk
test-clients-apk: ## apk of Alpine 3.20 and the newest Alpine: hosted upload/tenant-signed index/upgrade/remove/restore/purge, strict mode, mirrors (key, cache, credential, deny), oversize 413
	./tests/scripts/matrix/apk.sh

.PHONY: test-clients-delivery
test-clients-delivery: ## npm 10: redirect delivery failure modes: storage unreachable, Host-rewriting proxy, URL and Range after expiry, denylisted version (isolated stack only)
	./tests/scripts/matrix/delivery.sh
