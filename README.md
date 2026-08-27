# cachegate

cachegate is a SaaS platform for artifact and package/dependency management
across modern web and software supply chains. It acts as a caching
pull-through gateway in front of upstream package registries (npm, PyPI,
Maven, Docker/OCI, Go modules, and more), with integrated AI-assisted risk
scoring, security scanning, and compliance policy enforcement — helping
companies detect and mitigate software supply-chain attacks.

## Status

**Milestone 1A of Phase 1** ("core platform + npm/PyPI/NuGet end-to-end")
is working: multi-tenant auth, RBAC, usage metering, and a real
pull-through cache for npm, PyPI, and NuGet. Security scanning, compliance
policy enforcement, SSO, self-hosted packaging, and the remaining six
ecosystems aren't built yet.

Product scope and phased roadmap are defined in
the product scope doc; the current architecture (what's
actually wired up vs. still just an interface) is in
[`CLAUDE.md`](CLAUDE.md).

## Quickstart

```sh
make dev-db          # starts local PostgreSQL
make run             # starts the API server on :8080; prints a one-time
                      # admin token on first run against an empty database
curl localhost:8080/healthz
```

Every other route needs that token as a bearer token (or, for tools like
`pip` that only speak HTTP Basic, as the Basic auth password):

```sh
curl -H "Authorization: Bearer <token>" localhost:8080/npm/left-pad
```

```sh
make test    # go test ./...        (Postgres-backed tests self-skip without dev-db)
make test-db # runs those tests against dev-db
make build   # bin/cachegate
```

## Architecture

Request flow for a package fetch:

1. `internal/api`'s auth middleware resolves the request's bearer/Basic
   token to a tenant/project via `internal/auth`.
2. The ecosystem's handler (`internal/api/npm.go` etc.) parses the request
   and, for metadata, proxies it live from upstream with URLs rewritten to
   point back at cachegate. Binary artifacts go through
   `internal/cache.Gateway`.
3. `cache.Gateway` checks `internal/storage` for a tenant-scoped cache hit;
   on a miss it fetches via the matching `internal/registry.Adapter`,
   writes to storage, then serves.
4. Usage (`internal/usage`) is recorded with the actual bytes transferred
   and whether it was a hit.

Security scanning (`internal/scan`), compliance policy (`internal/policy`),
and AI-assisted risk scoring (`internal/ai`) are defined as interfaces but
not yet wired into this flow — see the product scope doc's Phase 2/3.

Each layer is a Go interface so ecosystems and backends can be added
independently: a new package manager is a new `internal/registry/<name>`
package implementing `registry.Adapter` plus a new
`internal/api/<name>.go` for protocol translation (see `CLAUDE.md` for the
exact pattern to follow); a new storage backend implements
`storage.Store`; a new compliance rule set implements `policy.Evaluator`.
