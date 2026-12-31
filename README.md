# Kurra Package Gateway

**One self-hosted cache for every package your engineers and CI pull, with
security checks at the door.**

[![Release](https://img.shields.io/github/v/release/kurra-dev/kurra?include_prereleases&sort=semver)](https://github.com/kurra-dev/kurra/releases)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE)
[![Website](https://img.shields.io/badge/web-kurra.dev-informational)](https://kurra.dev)

Point npm, pip, Maven, Go, Cargo, Docker, Helm, Terraform, apt and the rest
at Kurra instead of the public registries. Kurra fetches each package once,
stores it in your own S3-compatible bucket and serves every later request from
there. It also shows you what is coming in: known vulnerabilities, actively
exploited CVEs, lookalike package names and unverified signatures.

![A cached log4j-core 2.14.1 in the Kurra console: blocked for advisories that include Log4Shell, with each check's result](docs/images/package-details.png)

<sub>Log4Shell-era log4j-core, pulled through Kurra's Maven Central mirror. Its
advisories, CISA known-exploited status and the reputation and release-age
checks show in every edition; blocking it automatically for its advisories is an
Enterprise feature.</sub>

## Why teams run it

- **Builds stop breaking on upstream problems.** Docker Hub rate limits, a
  registry outage or a deleted package no longer fail CI. What you have pulled
  once keeps being served.
- **Faster, cheaper pulls.** Cached artifacts come from your own storage, inside
  your network, instead of over the internet on every build.
- **One place to see your supply chain.** Every package that enters the company
  passes one gateway, with its [OSV](https://osv.dev) advisories and CISA
  [Known Exploited Vulnerabilities](https://www.cisa.gov/known-exploited-vulnerabilities-catalog)
  status next to it.
- **Blocks dependency confusion.** A name you publish internally is never
  fetched from the public registry, even through a mirror.
- **A buffer against poisoned releases.** A version is held back until it is 7
  days old (you choose the number), giving a malicious or broken release time
  to be found and pulled before your builds use it; npm and pip pick the newest
  version old enough. Names that imitate popular packages (`reqests` for
  `requests`) are flagged, or refused if you prefer.
- **One service instead of five.** Kurra speaks each ecosystem's own protocol,
  so existing clients work unchanged. You can retire a separate Verdaccio,
  devpi, Athens, apt-cacher and pull-through registry, or use Kurra as a
  lighter alternative to Artifactory, Nexus or Harbor.

![Security advisories: every cached package version with an advisory, its highest severity, exploit likelihood and CISA known-exploited status](docs/images/security-advisories.png)

## Supported ecosystems

Caching mirrors and hosted (private) registries for 15 ecosystems:

| Languages                           | Containers and infrastructure                               | OS packages                                               |
| ----------------------------------- | ----------------------------------------------------------- | --------------------------------------------------------- |
| [npm](docs/npm/README.md)           | [Docker / OCI images](docs/docker/README.md)                | [apt](docs/apt/README.md)                                 |
| [PyPI](docs/pypi/README.md)         | [Helm charts](docs/helm/README.md)                          | [RPM](docs/rpm/README.md)                                 |
| [Maven](docs/maven/README.md)       | [Terraform providers and modules](docs/terraform/README.md) | [Alpine apk](docs/apk/README.md)                          |
| [NuGet](docs/nuget/README.md)       |                                                             | [Homebrew bottles](docs/homebrew/README.md) (mirror only) |
| [Go modules](docs/go/README.md)     |                                                             |                                                           |
| [Cargo](docs/cargo/README.md)       |                                                             |                                                           |
| [RubyGems](docs/rubygems/README.md) |                                                             |                                                           |
| [Composer](docs/composer/README.md) |                                                             |                                                           |

[Which security checks run for each ecosystem](docs/gateway/controls.md#which-ecosystems-each-control-covers).

![Mirrors: the default mirrors every tenant starts with, from crates.io and Docker Hub to PyPI and the Terraform Registry](docs/images/mirrors.png)

## Quickstart

You need a Kubernetes cluster ([kind](https://kind.sigs.k8s.io) on a laptop is
fine), `helm` and `jq`. The quickstart install brings its own PostgreSQL and S3-compatible
storage:

```sh
helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version 0.0.2-prerelease \
  -n kurra --create-namespace \
  --set-string configFile.server.base_url=http://localhost:8080 \
  --set configFile.security.allow_private_upstreams=true \
  --set-string secrets.credentialEncryptionKey="$(openssl rand -hex 32)" \
  --set-string secrets.urlSigningKey="$(openssl rand -hex 32)"

kubectl -n kurra rollout status deploy/kurra
kubectl -n kurra port-forward svc/kurra 8080:80 &
```

`allow_private_upstreams` lets Kurra use the bundled storage at its
in-cluster address. Leave it off in production.

On its first start Kurra creates a one-time admin token. Read it, then tell
Kurra to use the bundled storage. Every tenant brings its own bucket, and
until it has one, downloads fail with `424`:

```sh
TOKEN=$(kubectl -n kurra exec deploy/kurra -c kurra -- cat /var/lib/kurra/bootstrap-admin-token)
TENANT=$(curl -s -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/me | jq -r .tenant.id)
secret() { kubectl -n kurra get secret kurra-rustfs-credentials -o jsonpath="{.data.$1}" | base64 -d; }

curl -s -X PUT "localhost:8080/api/v1/tenants/$TENANT/bucket" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"auth_mode": "static", "bucket": "kurra", "region": "us-east-1",
       "endpoint": "http://kurra-rustfs-svc:9000", "force_path_style": true,
       "access_key_id": "'"$(secret RUSTFS_ACCESS_KEY)"'",
       "secret_access_key": "'"$(secret RUSTFS_SECRET_KEY)"'"}' \
  -o /dev/null -w '%{http_code}\n'      # 200
curl -s -X POST "localhost:8080/api/v1/tenants/$TENANT/bucket/test-connection" \
  -H "Authorization: Bearer $TOKEN"     # {"ok":true,...}
```

Now pull through the cache:

```sh
# npm (writes the registry to this project's .npmrc)
npm config set --location=project registry http://localhost:8080/npm/npmjs/
npm config set --location=project //localhost:8080/npm/npmjs/:_authToken "$TOKEN"
npm install left-pad

# pip
pip install --index-url "http://kurra:$TOKEN@localhost:8080/pypi/pypi/simple/" requests
```

Run the same install again and it comes from your cache. The first time it
starts, Kurra also downloads the OSV advisory data in the background. This
takes a while.

Versions published in the last 7 days are held back, so npm and pip install the
newest release older than that; a client that asks for a newer one by number
gets a `451` that says when it will be available. Set `min_age_days` to change
the wait, or to `0` to turn it off; see
[minimum release age](docs/minimum-release-age/README.md).

Docker and Helm registries each get a hostname of their own, so they need a
wildcard DNS name; see [docs/docker](docs/docker/README.md). To sign in to the
web console, set up GitHub sign-in: [docs/oidc/github](docs/oidc/github/README.md).

### Going to production

- **Kubernetes:** [`deploy/README.md`](deploy/README.md) covers TLS,
  your own PostgreSQL and bucket, upgrades and metrics. The chart's own options
  are in [`deploy/helm/kurra/README.md`](deploy/helm/kurra/README.md).
- **A single VM:** the release binary under systemd, on
  [AWS](docs/aws-quickstart.md) (EC2, RDS, S3) or
  [Google Cloud](docs/gcp-quickstart.md) (Compute Engine, Cloud SQL, Cloud
  Storage). The same steps work on any Linux host with PostgreSQL 16+ and an
  S3-compatible store.

> [!NOTE]
> **Kurra is early.** It runs every day, but releases are still
> pre-releases. The API, configuration, database schema and packaging may
> change between them, with no upgrade path guaranteed yet. Read the release
> notes before you upgrade.

## Open source and Enterprise

The open-source edition is the whole gateway, including holding back brand-new
releases, catching lookalike names and blocking packages by hand. Enterprise
adds automatic refusal on advisories and licenses, and the controls larger
organizations need.

|                                                                                                    | Open source (AGPL-3.0) | Enterprise |
| -------------------------------------------------------------------------------------------------- | :--------------------: | :--------: |
| Caching mirrors for all 15 ecosystems                                                              |           ✓            |     ✓      |
| Hosted registries, with signing keys you hold                                                      |    ✓ (3 per tenant)    |     ✓      |
| Tenants                                                                                            |           2            |     ✓      |
| Dependency-confusion protection                                                                    |           ✓            |     ✓      |
| OSV advisories and CISA KEV status on every package                                                |           ✓            |     ✓      |
| Signature, attestation and digest checks recorded                                                  |           ✓            |     ✓      |
| Web console, REST API, [Terraform provider](https://github.com/kurra-dev/terraform-provider-kurra) |           ✓            |     ✓      |
| Scoped API tokens, built-in roles, audit log                                                       |           ✓            |     ✓      |
| GitHub sign-in                                                                                     |           ✓            |     ✓      |
| Minimum release age (7 days by default)                                                            |           ✓            |     ✓      |
| Typosquat detection (warns by default, or blocks)                                                  |           ✓            |     ✓      |
| Manual blocks and exceptions                                                                       |           ✓            |     ✓      |
| Block vulnerable or known-exploited versions automatically                                         |                        |     ✓      |
| License policy                                                                                     |                        |     ✓      |
| Enforce signatures and build attestations                                                          |                        |     ✓      |
| SBOMs for cached images and charts                                                                 |                        |     ✓      |
| SSO (SAML and OIDC), custom roles, workload identity                                               |                        |     ✓      |
| Fetch coordination and tenant rate limits shared across replicas                                   |                        |     ✓      |

| Blocked packages | Roles |
| --- | --- |
| ![Blocked packages: log4j-core 2.14.1 refused by the vulnerability advisory gate, with when and how often it was blocked](docs/images/blocked-packages.png) | ![Roles: the system roles and their permissions; custom roles are Enterprise](docs/images/roles.png) |

## How it works

```
 developers, CI ──▶ Kurra ──▶ checks ──▶ cache hit? ──yes──▶ your bucket
                                              │
                                              no
                                              ▼
                                     public or private upstream
                                     (fetched once, verified, stored)
```

Every request is authenticated and scoped to a tenant. Kurra checks the name
and version against policy and then serves the stored copy. On a miss it
fetches from the upstream once, however many clients ask at the same time,
checks it against the digest the upstream published and stores it. Upstream credentials are stored
encrypted and never reach a client. Large artifacts can be redirected straight
to storage.
[`docs/gateway`](docs/gateway/README.md) describes every control and the order
it runs in.

## Telemetry

Kurra does not report usage unless you turn it on. If you set
`KURRA_TELEMETRY=enabled`, each replica sends a short daily report to
`telemetry.kurra.dev`. It covers the version, which ecosystems were used and
the number of organizations, tenants and upstreams. It never includes package
names, user data or credentials. [`docs/telemetry.md`](docs/telemetry.md)
lists every field.

## Developing

```sh
make dev-deps        # starts local PostgreSQL and rustfs
make run             # API server on :8080; prints a one-time admin token
                     # on first run against an empty database
curl localhost:8080/healthz
```

`make help` lists every target. They are grouped by domain under
[`make/`](make), and a variant is a variable, not an extra target
(`EDITION=enterprise`, `E=npm`, `DEVLOGIN=1`; see the top of
[`Makefile`](Makefile)). `make run` reads a gitignored `.env` if one exists;
copy [`.env.example`](.env.example) to start. The REST API conventions are in
[`contributing/api.md`](contributing/api.md), and [`tests/`](tests) has one
folder per ecosystem that tests the cache with that ecosystem's real client.

## Contributing

Issues and pull requests are welcome. A pull request needs a signed
Contributor License Agreement before it can be merged; see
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
