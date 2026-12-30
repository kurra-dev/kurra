# Kurra

> [!NOTE]
> **Kurra is in an early phase of development.** It is functional and
> used daily, but it is not yet stable. Breaking changes to the API, the
> configuration, the database schema and the deployment packaging are
> expected between releases, and no upgrade path is guaranteed yet. Run it,
> try it, file issues, but do not depend on it for production traffic
> without reading the release notes first.

**_Kurra_** is a self-hostable caching gateway for package registries with
security and compliance built in. Point your package managers at Kurra
instead of the public registries and it caches everything your teams pull,
serves it fast and reliably from your own storage, and gives you one place
to see, control and gate what enters your software supply chain. One
deployment covers application dependencies, container images and
infrastructure-as-code.

## Features

- **One gateway for 14 ecosystems.** Pull-through caching for npm, PyPI,
  Maven, NuGet, Go modules, Cargo, RubyGems, Composer, Docker/OCI images,
  Helm charts, Terraform providers and modules, and apt, RPM and Alpine apk
  packages, each behind the ecosystem's own native protocol so existing
  clients work unchanged.
- **Hosted registries.** Publish your own packages, images, charts and OS
  packages to Kurra alongside the mirrors, with per-registry namespaces and
  signing keys you hold.
- **Your storage, your network.** Artifacts live in your own S3-compatible
  bucket. Upstream credentials are stored encrypted and never reach a
  client. Self-hosted or VPC deployment is a first-class target, not an
  afterthought.
- **Multi-tenant from the ground up.** Organisations and tenants, scoped API
  tokens with expiry, role-based access control, usage metering and audit
  logging, all tenant-isolated at the schema level.
- **Security intelligence included.** Advisory data from
  [OSV](https://osv.dev) and CISA's [Known Exploited Vulnerabilities](https://www.cisa.gov/known-exploited-vulnerabilities-catalog) catalogue
  is synced in every edition, so vulnerability status is visible next to
  every cached package without a licence.
- **Supply-chain gates.** Block vulnerable or known-exploited packages,
  detect typosquats, enforce a minimum release age, generate SBOMs and apply
  denylist or isolate policies per tenant. (Enforcement is an enterprise
  capability layered on the open-source core.)
- **Resilient delivery.** Resumable range downloads, optional redirect
  straight to storage for large artifacts, graceful drains on rollout, and
  rate limiting both toward your clients and toward upstream registries.
- **Web console and API.** A browser console for the day-to-day
  (registries, credentials, tokens, users, advisories, usage) on top of a
  documented REST API.
- **Ready to deploy.** A Helm chart for Kubernetes, with PostgreSQL and an
  S3-compatible store as the only dependencies.

An unlicensed deployment runs with at most two tenants and three active
hosted registries per tenant. The first tenant is created for you; creating
the second takes an organization owner (with GitHub sign-in, the first person
to sign in becomes one; see [`deploy/README.md`](deploy/README.md)). An enterprise licence raises both and adds
SSO (SAML/OIDC), custom roles, policy enforcement and distributed
rate-limiting across replicas.

## Quickstart

This is the development loop, run from a clone. To run a release, see
[Running kurra](#running-kurra) below.

```sh
make dev-deps        # starts local PostgreSQL and rustfs
make run             # starts the API server on :8080; prints a one-time
                     # admin token on first run against an empty database
curl localhost:8080/healthz
```

Every other route needs that token. The admin API takes it as a bearer token.
Each package route takes it the way its own client sends it: most accept a
bearer token or the HTTP Basic password (any username), npm takes a bearer
token only, Cargo the bare token as the `Authorization` header, and PyPI,
apt, RPM and Alpine take the Basic password only:

```sh
curl -H "Authorization: Bearer <token>" localhost:8080/npm/npmjs/left-pad
```

## Running kurra

- **Kubernetes:** the Helm chart, [`deploy/README.md`](deploy/README.md) and
  [`deploy/helm/kurra/README.md`](deploy/helm/kurra/README.md).
- **The release binary on a VM:** [`docs/aws-quickstart.md`](docs/aws-quickstart.md)
  walks through EC2, RDS and S3 under systemd: config files, a service unit,
  an external database and a bucket. [`docs/gcp-quickstart.md`](docs/gcp-quickstart.md)
  does the same on Compute Engine, Cloud SQL and Cloud Storage. The same steps
  apply on any Linux host with PostgreSQL 16+ and an S3-compatible store.

Per-ecosystem setup, including how to point each client at Kurra,
lives under [`docs/`](docs): for example
[`docs/npm/README.md`](docs/npm/README.md),
[`docs/docker/README.md`](docs/docker/README.md) and
[`docs/apt/README.md`](docs/apt/README.md).

## Telemetry

Kurra does not report usage unless you turn it on. If you set
`KURRA_TELEMETRY=enabled`, each replica sends a short daily report to
`telemetry.kurra.dev`. It covers the version, which ecosystems were used and
the number of organizations, tenants and upstreams. It never includes package
names, user data or credentials. [`docs/telemetry.md`](docs/telemetry.md)
lists every field.

## Developing

`make help` lists every target.

Targets are grouped by domain under [`make/`](make) and variants are variables, not extra targets
(`EDITION=enterprise`, `E=npm`, `DEVLOGIN=1`; see the top of [`Makefile`](Makefile)). 

`make run` reads a gitignored `.env` if one exists; copy [`.env.example`](.env.example) to get started. 
The REST API conventions are in [`contributing/api.md`](contributing/api.md), and
[`tests/`](tests) has one folder per ecosystem exercising the cache with each ecosystem's real client.

## Contributing

Issues and pull requests are welcome. Pull requests need a signed Contributor
License Agreement before they can be merged; see
[CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately as
described in [SECURITY.md](SECURITY.md).

## Data attribution

Advisory data synced from [OSV](https://osv.dev) is made available under
each source's own licence: GitHub Security Advisories are CC-BY 4.0, and
distribution sources vary. Each record carries its originating source, and
Kurra stores records unmodified.

The known-exploited flags next to advisories come from CISA's
[Known Exploited Vulnerabilities](https://www.cisa.gov/known-exploited-vulnerabilities-catalog)
catalogue, released under CC0 1.0
([licence](https://www.cisa.gov/sites/default/files/licenses/kev/license.txt)).
Using it does not authorise the CISA logo or DHS seal, and it is not an
endorsement by CISA or DHS; links inside the catalogue belong to their own
sites.

