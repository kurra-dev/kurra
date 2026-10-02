# Self-hosted deployment

A production docker-compose stack for kurra: Postgres, rustfs (the
S3-compatible blob store kurra uses everywhere — kurra has no local-disk
storage backend), and kurra itself. For local development instead, see
the repo root's [`README.md`](../README.md) and
`deploy/docker-compose.dev.yml`.

## Prerequisites

- Docker
- Docker Compose v2 (the `docker compose` subcommand, not the standalone
  `docker-compose` v1 binary)

## Quickstart

```sh
cd deploy
cp .env.example .env
```

Edit `.env` and fill in, at minimum:

- `KURRA_CREDENTIAL_ENCRYPTION_KEY` and `KURRA_URL_SIGNING_KEY` — generate
  each with `openssl rand -hex 32` (use two different values). **Do not
  skip this.** Both default to a random-per-process key if left unset,
  and every restart of the `kurra` container — a crash, an upgrade, a
  plain `docker compose restart` — starts a new process that silently
  mints a new one, permanently breaking every secret the previous process
  had encrypted (a tenant's stored upstream credential, an in-flight
  Terraform archive URL). There is no error until something later tries
  to use the now-broken secret.
- `KURRA_POSTGRES_PASSWORD`
- `KURRA_S3_ACCESS_KEY_ID` / `KURRA_S3_SECRET_ACCESS_KEY`
- `KURRA_S3_ENDPOINT` — your server's real hostname/IP on rustfs's
  published `9000` port, not the compose-internal `rustfs` hostname. See
  the comment above it in `.env.example`: kurra hands real clients
  (`docker pull`, `pip`, `npm`, `terraform`, ...) a presigned URL straight
  to this endpoint, so it has to be reachable by them, not just by kurra
  itself.

Then, from `deploy/` (so `docker compose` auto-loads `.env` from this
directory):

```sh
docker compose up -d
```

Wait for the stack to become healthy, then:

```sh
curl -f http://localhost:8080/healthz
```

kurra bootstraps a default organization/tenant and a one-time admin token
the first time it starts against an empty database, and logs it — it is
never shown again. Find it with:

```sh
docker compose logs kurra | grep "bootstrapped default organization"
```

The logged line includes `organization_id`, `tenant_id`, and
`admin_token`. Use that token as a bearer token (or, for tools like `pip`
that only speak HTTP Basic, as the Basic auth password) against every
other route:

```sh
curl -H "Authorization: Bearer <token>" http://localhost:8080/npm/npmjs/left-pad
```

Or sign in to the web console at `http://localhost:8080/dashboard/` with
it (`KURRA_WEB_UI_ENABLED=true` by default in `.env.example`, unlike
kurra OSS's own off-by-default posture — see `docs/oidc/github/README.md`
if you'd rather set up "Sign in with GitHub" instead).

The new console (`web-new/`) is always served at
`http://localhost:8080/dashboard-new/`, with no flag. It shares `/dashboard/`'s origin, sign-in and session cookie: sign in at
`/dashboard/`, then change the URL to `/dashboard-new/`.

From the repo root, the same lifecycle is also available as Makefile
targets: `make prod-up`, `make prod-down`, `make prod-pull`.

## What's bundled vs. bring-your-own

| Piece | Bundled default | Swap for |
|---|---|---|
| Database | `postgres:16`, named volume | Any managed Postgres — set `KURRA_DATABASE_URL` directly on the `kurra` service and drop the `postgres` service from `docker-compose.yml`. Pure env-var change. |
| Blob storage | `rustfs/rustfs`, named volume — the only S3-compatible backend this project has actually run against | A real S3 bucket, Cloudflare R2, or another S3-compatible managed store — set `KURRA_S3_*` to that provider's values and drop the `rustfs`/`rustfs-init`/`rustfs-init-perms` services. Pure env-var change. |
| TLS | None bundled | See below. |

## TLS

No TLS-terminating reverse proxy is bundled here (no Caddy, no nginx). If
you already run an ingress or load balancer in front of your Docker
hosts, put this stack behind it and terminate TLS there — that's the
expected setup for most self-hosted deployments.

If you have no fronting proxy at all, kurra can terminate TLS itself:
set `KURRA_TLS_CERT_FILE`/`KURRA_TLS_KEY_FILE` (see the commented-out
lines in `.env.example`). Some TLS is not optional if you want browser
sign-in to work at all: the session cookie is always Secure, so
cookie-based sign-in silently doesn't work over plain HTTP, whether that
HTTPS terminates at your own ingress or at kurra itself.

## Image tags

`docker-compose.yml` references the published, signed, SBOM-attested
image `ghcr.io/kurra-dev/kurra:${KURRA_IMAGE_TAG:-latest}` — built,
scanned, SBOM-attested (Syft, CycloneDX), and signed (cosign, keyless
OIDC) by this repo's own `.github/workflows/release.yml` on every tagged
release (see also `ci.yml`). Set `KURRA_IMAGE_TAG` in `.env` to a specific
`vX.Y.Z` release tag for anything but a quick trial, so upgrades are
deliberate.

If you need to build the image yourself instead — e.g. mirroring it into
an air-gapped internal registry — that's a manual override, not the
default path:

```sh
# from the repo root, not deploy/ — -f is resolved relative to cwd,
# and the build context (kurra's whole source tree) is "."
docker build -f deploy/Dockerfile -t your-registry/kurra:vX.Y.Z .
```

(equivalent to `make container-build` from the repo root, retagged).

## Telemetry

kurra reports pseudo-anonymous product-usage telemetry to
`telemetry.kurra.dev` once a day by default — which of the ten
ecosystems saw traffic, aggregate organization/tenant/upstream counts,
kurra's own version, and (on an enterprise build with a license loaded)
license-adoption/revocation data. It never includes artifact or package
names, tenant/organization names, request bodies, credentials, or
anything else about what your users actually pull through kurra — see
the telemetry design for the exact payload and privacy posture.

Set `KURRA_TELEMETRY=disabled` to turn it off entirely. A failed or
unreachable check-in never blocks startup or a request either way.

On an enterprise build, this also carries the license-revocation
check-in — disabling telemetry disables that too (see the design doc's
"Relationship to enterprise/licensetelemetry" section for why the two
aren't independently toggleable).

## Enterprise

This covers the OSS image only. Enterprise self-hosted deployment is a
separate, privately-distributed path not covered here.

## Helm chart

Not included in this pass — docker-compose only. A Helm chart is an
explicit, separate, deferred follow-up (see the product scope doc's Phase 1
checklist).

## Upgrading

```sh
# bump KURRA_IMAGE_TAG in .env first if pinning a new release
docker compose pull
docker compose up -d
```

Database migrations run automatically at kurra's own startup — no
separate migration step (see the repo root `CLAUDE.md`).
