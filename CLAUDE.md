# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

cachegate is a SaaS platform for artifact and package/dependency management
across modern software supply chains: a caching pull-through gateway in
front of upstream package registries (npm, PyPI, Maven, Docker/OCI, Go
modules, ...), with integrated AI-assisted risk scoring, security scanning,
and compliance policy enforcement, aimed at helping companies detect and
mitigate supply-chain attacks.

This is an early-stage scaffold: the HTTP server, storage, and
scan/policy/ai interfaces exist; only the npm adapter has a real (minimal)
upstream fetch implementation; there is no database, auth, or
multi-tenancy yet. Expect to be building most of this from the ground up
rather than extending mature subsystems.

## Commands

```sh
make run    # go run ./cmd/cachegate — starts the API server on :8080
make build  # bin/cachegate
make test   # go test ./...
make fmt    # gofmt -l -w .
make vet    # go vet ./...
```

Single test / single package:

```sh
go test ./internal/policy/...
go test ./internal/policy/ -run TestSeverityThreshold
```

`make lint` runs `golangci-lint`, which is not installed in this
environment — install it first (https://golangci-lint.run) or rely on
`make vet` + `make fmt`.

The module has zero external dependencies (stdlib only) by design — see
Conventions below before adding one.

## Architecture

The core request flow for a package fetch (partially implemented — see
Status above) chains through five packages, each defined by an interface so
implementations can be swapped or added independently:

1. **`internal/api`** — resolves the ecosystem + artifact path from the
   incoming HTTP request, looks up the matching adapter via
   `internal/registry.Manager`, and will route ecosystem-specific traffic
   (`/npm/`, `/pypi/simple/`, `/v2/` for OCI, ...) to it. Currently only
   exposes `/healthz`.
2. **`internal/registry`** — defines `Adapter` (one per package ecosystem)
   and `Manager` (routes an ecosystem name to its adapter). An adapter only
   knows how to talk to its upstream registry; it does not touch the cache
   itself. `internal/registry/npm` is the reference implementation new
   ecosystem adapters (`pypi`, `maven`, `docker`, ...) should mirror.
3. **`internal/storage`** — `Store` is the blob storage abstraction
   (content-addressed-ish, keyed by `registry.Artifact.CacheKey()`).
   `internal/storage/localfs` is the only implementation (local disk); a
   production object-storage backend is expected to be added as a sibling
   package implementing the same interface.
4. **`internal/scan`** + **`internal/ai`** — `scan.Scanner` inspects
   fetched artifact bytes and produces `scan.Finding`s (vulnerabilities,
   license issues, SBOM data). `ai.RiskScorer` is meant to contribute
   AI-derived findings (anomalous releases, typosquat scoring, natural
   language policy queries) into the same `scan.Report`. Neither has a real
   implementation yet — only the interfaces.
5. **`internal/policy`** — `Evaluator` turns a `scan.Report` into an
   `Allow` / `Quarantine` / `Block` `Verdict`. `SeverityThreshold` is the
   only implementation: a simple max-severity cutoff standing in for
   per-tenant compliance rule sets (license allow-lists, org-specific
   supply-chain rules) that are expected to become swappable per-tenant
   Evaluators later (a Rego/OPA-backed one is a likely direction).

**`internal/audit`** sits alongside this chain rather than in it: every
fetch and policy verdict should be recorded via `audit.Logger`, since
compliance audit trails are a core product requirement, not an
afterthought. It currently only logs structured JSON to stdout via
`log/slog` — it needs a durable sink (e.g. a Postgres table or shipped
off-host) before it's meaningful for compliance use, so don't treat the
current stdout logging as sufficient when building real audit features.

**`internal/config`** loads everything from `CACHEGATE_*` env vars with
local-dev defaults (`config.Load()`), no config file parsing.

## Conventions

- Everything under `internal/` — this is a single deployable service, not a
  library others import.
- Adding a package ecosystem = a new `internal/registry/<name>` package
  implementing `registry.Adapter`, registered in `cmd/cachegate/main.go`
  next to `npm.New()`.
- The module intentionally has no dependencies beyond the Go standard
  library so the scaffold builds and tests fully offline. Real scanning,
  AI, and database backends will need third-party packages eventually —
  that's expected — but keep unrelated additions dependency-free.
