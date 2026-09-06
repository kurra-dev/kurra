# kurra — run `make help` (or just `make`) to list available targets.
#
# Targets live in domain-specific files under make/ (make/Makefile.*.mk),
# included below. Structure and the self-documenting `help` target are
# adapted from:
# https://www.thapaliya.com/en/writings/well-documented-makefiles/

SHELL := /usr/bin/env bash
.DEFAULT_GOAL := help

APP_NAME         := kurra
BIN_DIR          := bin
IMAGE            := $(APP_NAME):dev
DEV_DATABASE_URL := postgres://kurra:kurra@localhost:5432/kurra?sslmode=disable
DEV_S3_ENDPOINT  := http://localhost:9000
DEV_S3_BUCKET    := kurra-dev
DEV_S3_ACCESS_KEY_ID     := kurra
DEV_S3_SECRET_ACCESS_KEY := kurra123

include $(wildcard make/*.mk)
include $(wildcard enterprise/make/*.mk)

##@ General

.PHONY: help
help: ## Display this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)
