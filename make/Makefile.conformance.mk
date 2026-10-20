##@ Ecosystem conformance (real clients behind an isolated proxy network)

# A separate Go module (tests/conformance) that runs real package-manager
# clients in ephemeral containers on a network whose only reachable service
# is kurra, then asserts on client results and on the request traces seen by
# kurra, the fixture upstream and a canary standing in for the real
# registries. Needs Docker; builds the kurra and fixture images from the
# working tree on first use. See tests/conformance/README.md.
#
# Selection: E=npm  V=10,11  S=cache-hit,install-package  CAT=cache
# Modes:     KEEP=1 (leave containers up)  VERBOSE=1  FORMAT=json|junit
#            OUT=results.xml  PAR=4  MATRIX=1 (print the compatibility grid)

CONFORMANCE_DIR := tests/conformance

# Values are never make-expanded ($(value)) and reach the shell as quoted
# environment variables ("$$E"), so selection text is data, not code.
# With nothing selected the whole matrix runs.
CONFORMANCE_SELECT = $(if $(or $(value E),$(value V),$(value S),$(value CAT)),,--all)

CONFORMANCE_FLAGS = $(CONFORMANCE_SELECT) \
	$(if $(value E),--ecosystem "$$E") $(if $(value V),--version "$$V") \
	$(if $(value S),--scenario "$$S") $(if $(value CAT),--category "$$CAT") \
	$(if $(value KEEP),--keep-containers) $(if $(value VERBOSE),--verbose) \
	$(if $(value FORMAT),--format "$$FORMAT") $(if $(value OUT),--output "$$OUT") \
	$(if $(value PAR),--parallel "$$PAR") $(if $(value MATRIX),--matrix)

.PHONY: test-conformance
test-conformance: ## Run the ecosystem conformance suite against the working tree (all cells, or narrow with E=npm V=11 S=cache-hit CAT=cache; KEEP=1, VERBOSE=1, FORMAT=junit OUT=file)
	cd $(CONFORMANCE_DIR) && go run ./cmd/conformance test $(CONFORMANCE_FLAGS)

.PHONY: test-conformance-unit
test-conformance-unit: ## Run the conformance framework's own unit tests (no Docker needed)
	cd $(CONFORMANCE_DIR) && go vet ./... && go test ./...

.PHONY: conformance-list
conformance-list: ## List the conformance suite's ecosystems, clients and scenarios
	@cd $(CONFORMANCE_DIR) && go run ./cmd/conformance list ecosystems && echo && go run ./cmd/conformance list clients && echo && go run ./cmd/conformance list scenarios
