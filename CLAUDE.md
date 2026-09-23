# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

kurra — a caching gateway for package registries with security and
compliance built in. Product scope and roadmap: `local/PRODUCT.md`. How the
system is built: `local/ARCHITECTURE.md`. Both live under the gitignored
`local/` directory (business-strategy and audit-report detail in that same
directory means the two aren't committed alongside them) — present in this
working environment, but absent on a fresh clone; don't point someone at
`docs/PRODUCT.md`/`docs/ARCHITECTURE.md`, that path doesn't exist. How the
REST API is designed — casing, error shape, status codes:
`contributing/api.md`. Read those, not this file, for context on the
product or the code — this file is only about how to work in the repo.

## How to operate here

- **Use Makefile targets** for anything reproducible — build, test, run,
  db setup, container. Run `make help` to list them all. Targets live in
  `make/Makefile.<domain>.mk`, grouped by `##@` category; if a task is
  worth repeating and doesn't have one yet, add it to the matching domain
  file (or a new one) instead of running the raw command ad hoc.
- **Keep comments short.** Don't restate what the code already says. A
  real design decision or tradeoff belongs in `local/ARCHITECTURE.md`, not
  a paragraph inline — link to it if the "why" matters, don't re-explain it.
- **Everything lives under `internal/`** — this is a single deployable
  service, not a library.
- **Tenant-scope from the start.** Any new tenant-scoped table or type
  carries a tenant id immediately; this repo doesn't retrofit
  multi-tenancy later.
- When adding an ecosystem adapter or another extension point, follow the
  pattern in `local/ARCHITECTURE.md`'s "Extending kurra" section rather
  than inventing a new shape.
- **`enterprise/` is a private git submodule**, uninitialized (empty) on a
  plain clone. `make build`/`make test`/`make ci` never touch it — that's
  intentional, not a bug. See `local/ARCHITECTURE.md`'s "Extending kurra"
  section for the build-tag mechanism, and `make submodule-init` /
  `make build-enterprise` if you have access.

## Commands

`make help` is the source of truth. The common loop:

```sh
make dev-db     # start local PostgreSQL
make db-migrate # apply pending migrations (the server also does this at startup)
make run        # start the API server (prints a one-time admin token on first run)
make test       # go test ./... — Postgres-backed tests self-skip without dev-db
make ci         # fmt-check + vet + lint + test
```

Single test:

```sh
go test ./internal/cache/ -run TestGatewayFetch_MissThenHit
```

`lint`/`ci` need `golangci-lint` installed locally (https://golangci-lint.run).

`make ci` self-skips Postgres/S3-backed integration tests without a live
`dev-db`/`dev-rustfs` — `make ci-full` (what `.github/workflows/ci.yml`
actually runs) adds those in. Real-client, per-ecosystem functional
tests (`tests/scripts/`, driven against `make dev-up`) run as `make
test-functional`; see `tests/README.md`.
