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

## Critical: `local/legacy/` is history, not authority

Anything under `local/legacy/` is a past idea, an earlier implementation, or
a problem statement as it was understood then. It explains how things got
here; it is **not** the authority on how a technical domain works or should
work. Never cite it as the reason something is correct, and verify any claim
in it against the code and the current source before relying on it. When it
conflicts with the code or a current document, the legacy document loses.

## How to operate here

- **Use Makefile targets** for anything reproducible — build, test, run,
  db setup, container. Run `make help` to list them all. Targets live in
  `make/Makefile.<domain>.mk`, grouped by `##@` category; if a task is
  worth repeating and doesn't have one yet, add it to the matching domain
  file (or a new one) instead of running the raw command ad hoc.
- **A variant of a target is a variable, not a new target.** `EDITION=`
  (oss/enterprise/saas) picks the build, `E=` the ecosystems a test target
  runs, `DEVLOGIN=1`, `STACK=isolated`, `RESET=1` and `HTML=1` switch a
  mode; they're documented at the top of `Makefile`. Add an ecosystem to
  the `FUNCTIONAL_ECOSYSTEMS`/`PUBLISH_ECOSYSTEMS`/`MX_SUITES` list, not a
  target, and keep helpers that only another target runs out of `make help`
  (no `##` comment).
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
  intentional, not a bug. The edition is decided by which `main` is built
  (`cmd/kurra` is open source; the enterprise entrypoints live in
  `enterprise/cmd/`), and the OSS tree must not import `enterprise/`
  (`make check-no-enterprise`). It has the same shape as this tree: `cmd/`,
  `internal/` (every package, so the compiler enforces that boundary),
  `make/`; `enterprise/provenancetest` is the one deliberate package outside
  `internal/`, so OSS hosted-registry tests can reach the real verifier. See `local/ARCHITECTURE.md`'s "Extending
  kurra" section, and `make submodule-init` /
  `make build EDITION=enterprise` if you have access.

## Commands

`make help` is the source of truth. The common loop:

```sh
make dev-deps   # start local PostgreSQL and rustfs
make db-migrate # apply pending migrations (the server also does this at startup)
make run        # start the API server (prints a one-time admin token on first run)
make test       # go test ./... — Postgres-backed tests self-skip without dev-deps
make ci         # fmt-check + vet + lint + test
```

Single test:

```sh
go test ./internal/cache/ -run TestGatewayFetch_MissThenHit
```

`lint`/`ci` need `golangci-lint` installed locally (https://golangci-lint.run).

`make ci` self-skips Postgres/S3-backed integration tests without a live
`make dev-deps` — `make ci-full` (what `.github/workflows/ci.yml`
actually runs) adds those in. Real-client, per-ecosystem functional
tests (`tests/scripts/`, driven against `make dev-up`) run as `make
test-functional` (one ecosystem: `E=npm`); see `tests/README.md`.
