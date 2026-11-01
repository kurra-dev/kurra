##@ Benchmark

# PKG is required and names one package (or a short list): never benchmark
# ./..., some packages pin every CPU. Postgres/rustfs-backed benchmarks run
# when `make dev-deps` is up and self-skip otherwise, as tests do.
BENCH     ?= .
COUNT     ?= 6
BENCHTIME ?= 1s
BASE      ?= origin/main
BENCH_DIR := $(BIN_DIR)/bench
BENCHSTAT ?= go run golang.org/x/perf/cmd/benchstat@v0.0.0-20261009192801-be2c69fb417e
BENCH_FLAGS = -test.run '^$$' -test.bench '$(BENCH)' -test.benchmem -test.count 1 -test.benchtime $(BENCHTIME) -test.timeout $(GO_TEST_TIMEOUT)

.PHONY: bench
bench: ## Run one package's benchmarks: PKG=./internal/cache (required), BENCH=regex, COUNT=6, BENCHTIME=1s; output in bin/bench/head.txt
	@test -n "$(PKG)" || { echo "set PKG, e.g. PKG=./internal/cache"; exit 1; }
	@mkdir -p $(BENCH_DIR)
	$(TEST_ENV) go test -timeout $(GO_TEST_TIMEOUT) $(GO_TAGS_FLAG) -run '^$$' -bench '$(BENCH)' -benchmem -count $(COUNT) -benchtime $(BENCHTIME) $(PKG) | tee $(BENCH_DIR)/head.txt

# Both sides are compiled once and then run alternately, COUNT rounds, so
# drift in machine load lands on both instead of skewing one.
.PHONY: bench-compare
bench-compare: ## bench PKG at BASE (default origin/main) and at the working tree, alternating COUNT rounds, then benchstat base vs head
	@test -n "$(PKG)" || { echo "set PKG, e.g. PKG=./internal/cache"; exit 1; }
	@mkdir -p $(BENCH_DIR)
	@rm -f $(BENCH_DIR)/base.txt $(BENCH_DIR)/head.txt
	@git worktree remove --force $(BENCH_DIR)/base-tree 2>/dev/null || true
	git worktree add -q --detach $(BENCH_DIR)/base-tree $(BASE)
	@set -e; trap 'git worktree remove --force $(BENCH_DIR)/base-tree' EXIT; \
	(cd $(BENCH_DIR)/base-tree && go test $(GO_TAGS_FLAG) -c -o $(CURDIR)/$(BENCH_DIR)/base.test $(PKG)); \
	go test $(GO_TAGS_FLAG) -c -o $(CURDIR)/$(BENCH_DIR)/head.test $(PKG); \
	for i in $$(seq $(COUNT)); do \
		echo "round $$i/$(COUNT)"; \
		(cd $(BENCH_DIR)/base-tree/$(PKG) && $(TEST_ENV) $(CURDIR)/$(BENCH_DIR)/base.test $(BENCH_FLAGS)) >> $(BENCH_DIR)/base.txt; \
		(cd $(PKG) && $(TEST_ENV) $(CURDIR)/$(BENCH_DIR)/head.test $(BENCH_FLAGS)) >> $(BENCH_DIR)/head.txt; \
	done
	$(BENCHSTAT) base=$(BENCH_DIR)/base.txt head=$(BENCH_DIR)/head.txt | tee $(BENCH_DIR)/compare.txt
