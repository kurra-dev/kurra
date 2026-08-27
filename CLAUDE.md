# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

cachegate is a SaaS platform for artifact and package/dependency management
across modern software supply chains: a caching pull-through gateway in
front of upstream package registries, with security scanning and
compliance controls built in, aimed at helping companies detect and
mitigate supply-chain attacks. Full product scope and the phased roadmap
live in `docs/PRODUCT.md` — read that before extending this beyond what's
described here.

**Current state (Milestone 1A of Phase 1 — "core platform + npm/PyPI/NuGet
end-to-end")**: a working multi-tenant caching gateway. npm, PyPI, and
NuGet are fully wired — auth, caching, and usage metering all work
end-to-end for these three. Security scanning, compliance policy
enforcement, SSO, self-hosted packaging, and the remaining six ecosystems
(Go modules, Cargo, Maven, Docker/OCI, Helm, Terraform) are not built yet —
see `docs/PRODUCT.md` for that roadmap.

## Commands

```sh
make dev-db      # starts local PostgreSQL (docker compose) — required before `make run`
make run         # go run ./cmd/cachegate — starts the API server on :8080
make build       # bin/cachegate
make test        # go test ./...        (Postgres-backed tests self-skip without a DB)
make test-db     # runs the Postgres-backed integration tests against dev-db
make fmt         # gofmt -l -w .
make vet         # go vet ./...
make dev-db-down # stops the local PostgreSQL container
```

Single test / single package:

```sh
go test ./internal/cache/...
go test ./internal/cache/ -run TestGatewayFetch_MissThenHit
```

`make lint` runs `golangci-lint`, not installed in this environment —
install it first (https://golangci-lint.run) or rely on `make vet` + `make fmt`.

On first run against an empty database, the server bootstraps a default
tenant/project and prints an admin API token once to stdout (see
`cmd/cachegate/main.go`'s `bootstrap`) — save it, there is no way to
retrieve it again. Every request, including the admin API, requires this
(or a token minted from it) as a bearer token or HTTP Basic password —
there is no session/cookie login (see Architecture below).

## Architecture

Request flow for a package fetch:

1. `internal/api`'s `withAuth` middleware (`auth_middleware.go`) resolves
   the bearer token — or HTTP Basic password, which is what `pip` sends —
   to an `auth.Principal` via `auth.TokenStore`.
2. The matching ecosystem handler (`npm.go` / `pypi.go` / `nuget.go`)
   parses the request into a `registry.Artifact`. Ecosystem routes mimic
   each upstream registry's own URL scheme (npm's `/-/` tarball
   convention, PyPI's simple-index JSON, NuGet's v3-flatcontainer), so
   existing package-manager tooling only needs a registry-URL config
   change to point at cachegate.
3. **Metadata is proxied live and rewritten, not cached**: a package's
   metadata document (npm's package doc, PyPI's simple index, NuGet's
   service index) is fetched fresh from upstream on every request, with
   the URLs inside it rewritten to point back at cachegate — otherwise the
   client would fetch the actual files directly from the upstream
   registry and bypass the cache. **Binary artifacts go through
   `internal/cache.Gateway.Fetch`**, which is what's actually cached.
4. `cache.Gateway` checks `storage.Store` for a hit (storage keys are
   tenant/project-scoped by `internal/cache`, not by `registry.Artifact`
   itself — the adapter interface stays ecosystem-pure). On a miss it
   calls the ecosystem's `registry.Adapter.Fetch`, writes the full
   response to storage, then serves from storage. It fetches fully into
   storage before serving back rather than streaming through — see the
   comment atop `internal/cache/cache.go` for why (correctness over
   latency for this milestone).
5. `internal/api`'s `serveArtifact` (`gateway.go`) streams the result to
   the client and records usage (`internal/usage.Recorder`) with the
   actual bytes transferred and whether it was a hit.

**Admin API** (`admin.go`, RBAC-checked via `rbac.go`) manages
projects/tokens/usage under a tenant. RBAC only gates the admin API — the
ecosystem fetch path is gated purely by token validity, matching how CI
systems actually use it. There is no HTTP endpoint to create a *new*
tenant (see `docs/PRODUCT.md`'s "self-serve signup deferred" — the only
tenant most deployments need is created by `bootstrap` in `main.go`).

**Data layer**: `internal/db` holds the PostgreSQL connection and a small
hand-rolled migration runner (`migrations/*.sql` via `go:embed`, tracked
in `schema_migrations` — no migration framework dependency).
`internal/tenancy`, `internal/auth`, and `internal/usage` each follow the
interface-in-package-root / implementation-in-`postgres`-subpackage
pattern (mirroring `storage.Store` / `storage/localfs`): the interface has
no PostgreSQL in it, so it's mockable without a real database, which is
what `internal/cache`'s tests rely on (`storage/localfs` + a fake
`registry.Adapter`, no network or DB needed).

**`internal/scan`, `internal/policy`, `internal/ai`** — interfaces only,
not wired into the request path yet. `scan.Scanner` will inspect fetched
bytes and produce findings; `policy.Evaluator` will turn a `scan.Report`
into an allow/quarantine/block verdict; `ai.RiskScorer` will contribute
AI-derived findings. This is Phase 2/3 work per `docs/PRODUCT.md`.

**`internal/audit`** still only logs structured JSON to stdout — a
durable sink is Phase 3 work, not this milestone's.

## Conventions

- Everything under `internal/` — this is a single deployable service, not
  a library others import.
- Adding a package ecosystem = a new `internal/registry/<name>` package
  implementing `registry.Adapter` (the upstream fetch, ecosystem-pure) plus
  a new `internal/api/<name>.go` (protocol translation: parse the request
  into a `registry.Artifact`, proxy+rewrite metadata live, call
  `serveArtifact` for binary content) — see `npm.go` / `pypi.go` /
  `nuget.go` for the shape to follow. Register the adapter in
  `cmd/cachegate/main.go` and add its routes in `internal/api/router.go`.
- Every tenant-scoped table/type carries a `tenant_id` / `TenantID` from
  the start (shared-schema multi-tenancy — see `docs/PRODUCT.md`).
  Retrofitting this later is far more expensive than including it now.
- The module is no longer dependency-free — `internal/db` added
  `github.com/jackc/pgx/v5`, the first external dependency, deliberately:
  see the package comment in `internal/db/db.go`. Keep additions beyond
  that intentional; this still isn't a place to reach for a dependency
  where the standard library is a short path away.
