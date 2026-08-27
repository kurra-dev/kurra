# cachegate

cachegate is a SaaS platform for artifact and package/dependency management
across modern web and software supply chains. It acts as a caching
pull-through gateway in front of upstream package registries (npm, PyPI,
Maven, Docker/OCI, Go modules, and more), with integrated AI-assisted risk
scoring, security scanning, and compliance policy enforcement — helping
companies detect and mitigate software supply-chain attacks.

## Status

Early scaffold. The HTTP server, storage, and policy/scan/ai interfaces
exist; only the npm adapter has a (minimal) upstream fetch implementation,
and there is no persistent database, auth, or multi-tenancy yet.

Product scope and phased roadmap are defined in
the product scope doc — start there for what's planned
(nine target ecosystems, hybrid cloud/self-hosted deployment, phased
compliance rollout) before extending the scaffold.

## Quickstart

```sh
make run   # starts the API server on :8080
curl localhost:8080/healthz
```

```sh
make test  # go test ./...
make build # bin/cachegate
```

## Architecture

Request flow for a package fetch (target design; only partially wired up):

1. `internal/api` resolves the ecosystem + artifact path from the incoming
   request and looks up the matching adapter via `internal/registry`.
2. The adapter (`internal/registry/npm`, and future `pypi`, `maven`,
   `docker`, ...) checks `internal/storage` for a cached copy. On a cache
   miss, it fetches from the upstream registry.
3. The fetched artifact is streamed through `internal/scan` (vulnerability
   lookups, SBOM generation, license detection, AI risk scoring via
   `internal/ai`) and the results are handed to `internal/policy`, which
   returns an allow / quarantine / block verdict.
4. `internal/audit` records the fetch and verdict regardless of outcome.
5. Allowed artifacts are written to `internal/storage` and served.

Each of these is a Go interface (`storage.Store`, `registry.Adapter`,
`scan.Scanner`, `policy.Evaluator`, `ai.RiskScorer`) so ecosystems and
backends can be added independently: a new package manager is a new
`internal/registry/<ecosystem>` package implementing `registry.Adapter`; a
new storage backend implements `storage.Store`; a new compliance rule set
implements `policy.Evaluator`.
