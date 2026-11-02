##@ Fair-queuing validation (kind)

# The end-to-end fair-queuing validation on the kind stack (tests/kindfq):
# a fake upstream, HAProxy and Valkey beside kurra, a load generator Job and
# a host-side runner that scrapes every pod and checks the pass criteria.
# Needs the cluster from `make kind-up`; see tests/kindfq/README.md.
# Every KFQ_* variable is read by tests/kindfq/kindfq.sh (deploy) or passed
# to the runner (run, eval).
KFQ_SCENARIO ?=
KFQ_RUN      ?=
KFQ_BASE     ?=
KFQ_REF      ?=
KFQ_TAG      ?=
KFQ_RUN_ARGS  = $(if $(KFQ_ROUTING),-routing $(KFQ_ROUTING)) $(if $(KFQ_BASE),-base $(KFQ_BASE)) $(if $(KFQ_REF),-ref $(KFQ_REF)) $(if $(KFQ_TAG),-tag $(KFQ_TAG))
KINDFQ_BIN   := $(BIN_DIR)/kindfq/kindfq

.PHONY: kindfq-bin
kindfq-bin:
	@go build -o $(KINDFQ_BIN) ./tests/kindfq/cmd/kindfq

.PHONY: kind-fq-deploy
kind-fq-deploy: kindfq-bin ## Switch the kind stack to one validation configuration and create its tenants: KFQ_EDITION=oss|enterprise KFQ_IMAGE=head|base KFQ_REPLICAS=1 KFQ_ROUTING=haproxy|roundrobin|traefik KFQ_TOTAL=64 KFQ_FQ=on|off KFQ_SPOOL_BUDGET=bytes KFQ_QUOTA_WINDOW=6m (images cached by source trees)
	tests/kindfq/kindfq.sh deploy
	$(KINDFQ_BIN) setup

.PHONY: kind-fq-images
kind-fq-images: ## Build (or reuse) the kurra and fake-upstream images for KFQ_EDITION and KFQ_IMAGE without deploying
	tests/kindfq/kindfq.sh images

.PHONY: kind-fq-run
kind-fq-run: kindfq-bin ## Run one validation scenario against the deployed configuration and evaluate it: KFQ_SCENARIO=tests/kindfq/scenarios/x.json [KFQ_BASE=run dir] [KFQ_REF=run dir] [KFQ_ROUTING=...]
	@test -n "$(KFQ_SCENARIO)" || { echo "set KFQ_SCENARIO, e.g. KFQ_SCENARIO=tests/kindfq/scenarios/smoke-light.json"; exit 1; }
	$(KINDFQ_BIN) run -scenario $(KFQ_SCENARIO) $(KFQ_RUN_ARGS)

.PHONY: kind-fq-eval
kind-fq-eval: kindfq-bin ## Evaluate a finished run again: KFQ_RUN=bin/kindfq/results/<run> [KFQ_BASE=run dir] [KFQ_REF=run dir]
	@test -n "$(KFQ_RUN)" || { echo "set KFQ_RUN to a run directory under bin/kindfq/results"; exit 1; }
	$(KINDFQ_BIN) eval -dir $(KFQ_RUN) $(if $(KFQ_BASE),-base $(KFQ_BASE)) $(if $(KFQ_REF),-ref $(KFQ_REF))

.PHONY: kind-fq-collect
kind-fq-collect: kindfq-bin ## Scrape every kurra pod and the node once into bin/kindfq/results/snapshot-*, and print the node's usage
	$(KINDFQ_BIN) collect

.PHONY: kind-fq-purge
kind-fq-purge: kindfq-bin ## Empty the deployed edition's validation buckets in rustfs (kind-fq-run does this before every run)
	$(KINDFQ_BIN) purge

.PHONY: kind-fq-status
kind-fq-status: ## Show the deployed validation configuration and its pods
	tests/kindfq/kindfq.sh status

.PHONY: test-kindfq
test-kindfq: ## Unit-test the validation tooling (fake upstream, evaluator); no cluster needed
	go test ./tests/kindfq/...
