# kurra

kurra is a SaaS platform for artifact and package/dependency management
across modern web and software supply chains. It acts as a caching
pull-through gateway in front of upstream package registries (npm, PyPI,
Maven, Docker/OCI, Go modules, and more), with integrated AI-assisted risk
scoring, security scanning, and compliance policy enforcement — helping
companies detect and mitigate software supply-chain attacks.

## Status

Phase 1's core platform (multi-tenant auth, RBAC, usage metering) and all
nine originally-scoped ecosystems are working: npm, PyPI, NuGet, Go
modules, Cargo, Maven, Docker/OCI, Helm, Terraform. A tenth, apt
(Debian/Ubuntu/PPAs/vendor repos), has since been added — pull-through
only, no self-hosted publish; see [`docs/apt/README.md`](docs/apt/README.md).
Several have real, documented gaps — see the architecture doc's design
decisions before treating any of them as production-ready. Security
scanning, compliance policy enforcement, SSO, and self-hosted packaging
aren't built yet.

Product scope and phased roadmap: the product scope doc.
Architecture — what's actually wired up vs. still just an interface:
the architecture doc.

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
make build   # bin/kurra
```

Run `make help` for the full list — targets are grouped by domain under
[`make/`](make) (build, test, ci, container, development, database).

### Optional local config

`make run` reads a `.env` file if one exists (gitignored, never committed).
Copy [`.env.example`](.env.example) to `.env` and fill in what you need —
e.g. GitHub OAuth App credentials to exercise "Sign in with GitHub"
locally, see [`docs/oidc/github/README.md`](docs/oidc/github/README.md).
Nothing in it is required for the quickstart above.

To manually validate the cache against the running server, see
[`tests/`](tests) — one folder per ecosystem, using each one's real
client where available and curl otherwise.

## Architecture

See the architecture doc for the request flow,
the layer-by-layer breakdown, and the pattern to follow when adding an
ecosystem or backend.
