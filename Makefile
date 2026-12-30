# kurra — run `make help` (or just `make`) to list available targets.
#
# Targets live in domain-specific files under make/ (make/Makefile.*.mk),
# included below. Structure and the self-documenting `help` target are
# adapted from:
# https://www.thapaliya.com/en/writings/well-documented-makefiles/
#
# Variants of one target are selected with variables, not separate targets:
#   EDITION=oss|enterprise|saas   which build (Go tags)
#   E=npm,pypi                    which ecosystems a test target runs
#   DEVLOGIN=1                    the dev-only login build (run)
#   DEVQUOTA=1                    the build that honours KURRA_DEV_QUOTA_WINDOW, a shorter
#                                 Docker Hub share window for test runs (build, run)
#   V=11 S=cache-hit CAT=cache    which client versions / scenarios / categories
#                                 test-conformance runs (E= picks ecosystems);
#                                 KEEP=1, VERBOSE=1, FORMAT=junit OUT=file switch a mode
#   MEASURE=1                     popular-names reports the false-positive rate instead of writing
#   KIND_REPLICAS=2 KIND_BUILD=   dev-up: replica count; an empty KIND_BUILD reuses the kurra:kind image
#   KIND_HTTPS_PORT=443           dev-up: host port for HTTPS (other values suit host-side clients only);
#   KIND_HTTP_PORT=80 KIND_PG_PORT=5432 KIND_S3_PORT=9000 KIND_VALKEY_PORT=6379  the other host ports
#   KIND_CLUSTER=kurra-kind       the kind cluster's name
#   KIND_ENV_FILE=path            dev-up: the .env whose GitHub/SSO/telemetry settings it passes on (default: .env)
#   KIND_OSV_SYNC=1               dev-up: turn the OSV advisory sync on (off by default: the first import is several GB)
#   KIND_GCP_SERVICE_ACCOUNT=email KIND_GCP_CREDENTIALS=path  dev-up: turn Google Cloud Storage buckets on, with kurra's
#                                 own service account and a credentials file for it (deploy/kind/README.md)
#   KFQ_EDITION=oss KFQ_IMAGE=head kind-fq-deploy: the fair-queuing validation's configuration;
#   KFQ_REPLICAS=1 KFQ_ROUTING=haproxy   also KFQ_TOTAL, KFQ_FQ, KFQ_SPOOL_BUDGET, KFQ_QUOTA_WINDOW
#                                 (see tests/kindfq/kindfq.sh); KFQ_SCENARIO, KFQ_BASE, KFQ_REF and
#                                 KFQ_RUN pick what kind-fq-run and kind-fq-eval run
#   PKG=./internal/x BENCH=re     bench, bench-compare: which package (required) and benchmarks;
#                                 COUNT=6 rounds, BENCHTIME=1s, BASE=origin/main (bench-compare's baseline ref)
#   SINCE=origin/main SHARD=1/4   webnew-test: only the tests a change since that ref reaches; one slice of n

SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

APP_NAME         := kurra
BIN_DIR          := bin
IMAGE            := $(APP_NAME):dev

# Reported as the telemetry kurra_version; VERSION=x.y.z overrides.
VERSION         ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
VERSION_LDFLAGS  = -X main.version=$(VERSION)

comma := ,
space := $(subst ,, )

# --- Editions ---------------------------------------------------------------

EDITION ?= oss
ifeq ($(filter $(EDITION),oss enterprise saas),)
$(error EDITION must be oss, enterprise or saas (got "$(EDITION)"))
endif

GO_TAGS_oss        :=
GO_TAGS_enterprise := enterprise
GO_TAGS_saas       := enterprise,saas

# The main package each edition builds: the enterprise entrypoints live in the
# private enterprise/ submodule.
MAIN_PKG_oss        := ./cmd/kurra
MAIN_PKG_enterprise := ./enterprise/cmd/kurra
MAIN_PKG_saas       := ./enterprise/cmd/kurra-saas
MAIN_PKG             = $(MAIN_PKG_$(EDITION))

# DEVLOGIN adds the dev-only login endpoint (internal/devlogin) to any edition,
# DEVQUOTA the share window override (internal/quota).
GO_TAGS      = $(subst $(space),$(comma),$(strip $(GO_TAGS_$(EDITION)) $(if $(DEVLOGIN),devlogin) $(if $(DEVQUOTA),devquota)))
GO_TAGS_FLAG = $(if $(GO_TAGS),-tags $(GO_TAGS))
# golangci-lint takes --build-tags where go takes -tags.
LINT_TAGS_FLAG = $(if $(GO_TAGS),--build-tags $(GO_TAGS))

# Enterprise and SaaS builds need the private enterprise/ submodule.
EDITION_DEPS = $(if $(filter-out oss,$(EDITION)),submodule-init)
BIN_NAME     = $(APP_NAME)$(if $(filter-out oss,$(EDITION)),-$(EDITION))

# --- Dev services -----------------------------------------------------------

# The dev stack is a kind cluster (deploy/kind/kind.sh, see deploy/kind/README.md).
# These name the cluster and the host ports its ingress and dependencies are
# published on; a second stack beside the first needs every port changed.
KIND_CLUSTER     ?= kurra-kind
KIND_REPLICAS    ?= 2
KIND_BUILD       ?= 1
KIND_HTTP_PORT   ?= 80
KIND_HTTPS_PORT  ?= 443
KIND_PG_PORT     ?= 5432
KIND_S3_PORT     ?= 9000
KIND_VALKEY_PORT ?= 6379
KIND_OSV_SYNC    ?=
KIND_GCP_SERVICE_ACCOUNT ?=
KIND_GCP_CREDENTIALS     ?=
# An edition's make file adds its own kind.sh variables as KIND_ENV_<edition>.
KIND_ENV = KIND_CLUSTER=$(KIND_CLUSTER) KIND_REPLICAS=$(KIND_REPLICAS) KIND_BUILD=$(KIND_BUILD) \
	KIND_HTTP_PORT=$(KIND_HTTP_PORT) KIND_HTTPS_PORT=$(KIND_HTTPS_PORT) KIND_PG_PORT=$(KIND_PG_PORT) \
	KIND_S3_PORT=$(KIND_S3_PORT) KIND_VALKEY_PORT=$(KIND_VALKEY_PORT) KIND_OSV_SYNC=$(KIND_OSV_SYNC) \
	KIND_GCP_SERVICE_ACCOUNT=$(KIND_GCP_SERVICE_ACCOUNT) KIND_GCP_CREDENTIALS=$(KIND_GCP_CREDENTIALS) \
	EDITION=$(EDITION) $(KIND_ENV_$(EDITION))

# Where `make dev-deps` publishes the dependencies, for `make run` and the
# live-service tests.
DEV_DATABASE_URL := postgres://kurra:kurra@localhost:$(KIND_PG_PORT)/kurra?sslmode=disable
DEV_S3_ENDPOINT  := http://localhost:$(KIND_S3_PORT)
DEV_S3_BUCKET    := kurra-dev
DEV_S3_ACCESS_KEY_ID     := kurra
DEV_S3_SECRET_ACCESS_KEY := kurra123
DEV_VALKEY_ADDR  := localhost:$(KIND_VALKEY_PORT)

# The env that turns on the Postgres/rustfs (and, for enterprise builds,
# Valkey) backed tests, which self-skip without it.
TEST_ENV = KURRA_TEST_DATABASE_URL="$(DEV_DATABASE_URL)" \
	KURRA_TEST_S3_ENDPOINT="$(DEV_S3_ENDPOINT)" KURRA_TEST_S3_BUCKET="$(DEV_S3_BUCKET)" \
	KURRA_TEST_S3_REGION="us-east-1" \
	KURRA_TEST_S3_ACCESS_KEY_ID="$(DEV_S3_ACCESS_KEY_ID)" KURRA_TEST_S3_SECRET_ACCESS_KEY="$(DEV_S3_SECRET_ACCESS_KEY)" \
	$(if $(and $(filter-out oss,$(EDITION)),$(DEV_VALKEY_ADDR)),KURRA_TEST_VALKEY_ADDR="$(DEV_VALKEY_ADDR)")

# --- Per-ecosystem targets --------------------------------------------------

# $(call each-ecosystem,<kind>,<default list>,<script path prefix>,<script suffix>)
# runs <prefix><name><suffix> for every name in E (comma or space separated),
# or the default list when E is unset, stopping at the first failure.
# An unknown name fails up front with the valid ones.
define each-ecosystem
@valid="$(2)"; \
names="$(or $(subst $(comma), ,$(E)),$(2))"; \
for n in $$names; do \
	case " $$valid " in *" $$n "*) ;; *) echo "unknown $(1) ecosystem '$$n' — valid: $$valid" >&2; exit 1;; esac; \
done; \
for n in $$names; do \
	echo "==> $(1): $$n"; \
	$(3)$$n$(4) || exit 1; \
done
endef

# enterprise/make/ comes first: it sets the per-edition variables (CI_EXTRA_*,
# DEV_UP_DEPS_*, RUN_DEPS_*) that make/*.mk reads in prerequisite lists, which
# make expands as it parses each rule.
include $(wildcard enterprise/make/*.mk)
include $(wildcard make/*.mk)

##@ General

HELP_FILES := Makefile $(wildcard make/*.mk) $(wildcard enterprise/make/*.mk)

.PHONY: help
help: ## Display this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m [EDITION=oss|enterprise|saas] [E=<ecosystems>] ...\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-36s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(HELP_FILES)
