##@ Client matrix (real clients in containers)

# Regression checks driven by real clients (mvn, gradle, dotnet, go,
# crane, skopeo, docker, terraform, npm, pip, twine, uv, cargo, gem, bundler, composer, dnf, yum, apt, apk, ...) in containers. Containers and networks are
# named kurra-matrix-* and removed on exit. By default the matrix runs
# against an isolated stack built from the committed tree
# (tests/scripts/matrix/stack.sh); MX_STACK=dev runs it against the
# already-running `make dev-up EDITION=enterprise` stack instead (which may be
# older than the branch). Nothing here starts, resets or restarts the dev stack.
# See tests/scripts/matrix/lib.sh and tests/README.md.

# Each name is a tests/scripts/matrix/<name>.sh. smoke is the harness
# self-check (a container reaches the stack over TLS, the token works);
# delivery covers redirect-mode failure modes and only runs on the isolated stack.
MX_SUITES := smoke maven nuget oci helm helm-mirror terraform npm pypi cargo rubygems gomod composer rpm apt apk homebrew delivery

.PHONY: test-clients
test-clients: ## Build the isolated stack, run the real-client matrix (all suites, or E=oci,npm), tear the stack down
	@./tests/scripts/matrix/stack.sh up
	@rc=0; $(MAKE) --no-print-directory test-clients-run || rc=$$?; ./tests/scripts/matrix/stack.sh down; exit $$rc

.PHONY: test-clients-run
test-clients-run: ## Run the real-client matrix against an already-running stack: all suites, or E=oci,npm (names: see MX_SUITES in make/Makefile.matrix.mk)
	$(call each-ecosystem,client matrix,$(MX_SUITES),./tests/scripts/matrix/,.sh)

.PHONY: test-clients-stack-up
test-clients-stack-up: ## Build and start the isolated matrix stack (kurra-matrix-*; API :18080)
	./tests/scripts/matrix/stack.sh up

.PHONY: test-clients-stack-down
test-clients-stack-down: ## Remove the isolated matrix stack
	./tests/scripts/matrix/stack.sh down
