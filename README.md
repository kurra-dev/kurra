# kurra

kurra is a SaaS platform for artifact and package/dependency management
across modern web and software supply chains. It acts as a caching
pull-through gateway in front of upstream package registries (npm, PyPI,
Maven, Docker/OCI, Go modules, and more), with integrated AI-assisted risk
scoring, security scanning, and compliance policy enforcement, helping
companies detect and mitigate software supply-chain attacks.

## Status

Phase 1's core platform (multi-tenant auth, RBAC, usage metering) and all
nine originally-scoped ecosystems are working: npm, PyPI, NuGet, Go
modules, Cargo, Maven, Docker/OCI, Helm, Terraform. A tenth, apt
(Debian/Ubuntu/PPAs/vendor repos), has since been added: pull-through
mirrors and hosted registries whose Release files the tenant signs; see
[`docs/apt/README.md`](docs/apt/README.md).
Composer/PHP, RPM/yum, RubyGems and Alpine apk have since followed, each with
pull-through mirrors and hosted registries (both are in the open-source
build); see
[`docs/composer/README.md`](docs/composer/README.md),
[`docs/rpm/README.md`](docs/rpm/README.md),
[`docs/rubygems/README.md`](docs/rubygems/README.md) and
[`docs/apk/README.md`](docs/apk/README.md) (apk-tools v2 format; ADB is not
supported yet).
An unlicensed deployment runs with at most two tenants, and each tenant may
hold at most three active hosted registries across all ecosystems. An
enterprise license raises both.
Several have real gaps (e.g. Terraform doesn't cache `git::`-sourced
modules, Cargo's auth scheme is unverified against a real client) — don't
assume any of them is production-ready as-is. Security scanning
(advisory/OSV-driven blocking, typosquat detection, SBOM generation),
compliance policy enforcement (manual denylist/isolate controls), and SSO
(SAML/OIDC) are all real and shipped, as enterprise-only capabilities
layered on the OSS core above. The OSV advisory data itself is synced in
every edition (set `KURRA_OSV_SYNC_ENABLED=false` to turn it off; the first
start downloads about 1.26 GB, see [`deploy/README.md`](deploy/README.md)),
so the security advisories list and vulnerability status work without a
licence; only blocking on that data is enterprise.

### OSV data attribution

Advisory data synced from [OSV](https://osv.dev) is made available under
each source's own licence: GitHub Security Advisories are CC-BY 4.0, and
distribution sources vary. Each record carries its originating source, and
kurra stores records unmodified. Self-hosted docker-compose packaging is
done too — see [`deploy/README.md`](deploy/README.md).

The known-exploited flags next to advisories come from CISA's
[Known Exploited Vulnerabilities](https://www.cisa.gov/known-exploited-vulnerabilities-catalog)
catalogue, released under CC0 1.0
([licence](https://www.cisa.gov/sites/default/files/licenses/kev/license.txt)).
Using it does not authorise the CISA logo or DHS seal, and it is not an
endorsement by CISA or DHS; links inside the catalogue belong to their own
sites.

## Quickstart

```sh
make dev-deps        # starts local PostgreSQL and rustfs
make run             # starts the API server on :8080; prints a one-time
                      # admin token on first run against an empty database
curl localhost:8080/healthz
```

Every other route needs that token as a bearer token (or, for tools like
`pip` that only speak HTTP Basic, as the Basic auth password):

```sh
curl -H "Authorization: Bearer <token>" localhost:8080/npm/npmjs/left-pad
```

```sh
make test      # go test ./...        (Postgres-backed tests self-skip without dev-deps)
make test-full # runs those tests against dev-deps
make build     # bin/kurra
```

Run `make help` for the full list. Targets are grouped by domain under
[`make/`](make) (build, test, ci, deploy, development, database). Variants
are variables, not extra targets: `EDITION=enterprise`, `E=npm`, `DEVLOGIN=1`
(see the top of [`Makefile`](Makefile)).

### Optional local config

`make run` reads a `.env` file if one exists (gitignored, never committed).
Copy [`.env.example`](.env.example) to `.env` and fill in what you need,
e.g. GitHub OAuth App credentials to exercise "Sign in with GitHub"
locally, see [`docs/oidc/github/README.md`](docs/oidc/github/README.md).
Nothing in it is required for the quickstart above.

To manually validate the cache against the running server, see
[`tests/`](tests): one folder per ecosystem, using each one's real
client where available and curl otherwise.

## Architecture

kurra dispatches each request by ecosystem to a per-registry adapter
(`internal/registry`) behind a shared cache gateway (`internal/cache`): a
miss fetches from the tenant's configured upstream, authenticated with a
tenant credential, and stores the result in the tenant's blob store
(`internal/storage`); a hit serves straight from there. Every table and
type is tenant-scoped from the schema up (`internal/tenancy`,
`internal/org`). Enterprise-only capabilities — SSO, custom RBAC roles,
security scanning, compliance policy enforcement — build on this same
core, in the `enterprise/` submodule, which has its own entrypoints.
