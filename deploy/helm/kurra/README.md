# kurra Helm chart

A production Helm chart for self-hosted kurra deployment on Kubernetes.
For a single-VM self-hosted install instead, see `deploy/docker-compose.yml`
and `deploy/README.md` — that's a different, bundled-batteries posture
from this chart (see below).

## Prerequisites

- Kubernetes 1.23+ (this chart's Ingress template uses the
  `networking.k8s.io/v1` API, stable since 1.19)
- Helm 3
- A reachable PostgreSQL database and, for each tenant, an S3-compatible
  bucket — see "What's bundled vs. bring-your-own" and "Storage" below.
  **Nothing stateful is bundled by this chart.**

## Quickstart

```sh
helm install kurra deploy/helm/kurra \
  --set image.tag=vX.Y.Z \
  --set secrets.databaseURL="postgres://user:pass@my-postgres-host:5432/kurra?sslmode=require" \
  --set secrets.credentialEncryptionKey=$(openssl rand -hex 32) \
  --set secrets.urlSigningKey=$(openssl rand -hex 32)
```

Or write those into a values file and `helm install kurra deploy/helm/kurra -f my-values.yaml`
— see `values.yaml`'s comments for the full, documented schema; every
value is explained inline there.

**Do not skip `secrets.credentialEncryptionKey`/`secrets.urlSigningKey`.**
Both default to a random-per-process key inside kurra itself when left
unset, and every pod restart — a crash, a rolling upgrade, a node
eviction — starts a new process that silently mints a new one,
permanently breaking every secret the previous process had encrypted (a
tenant's stored upstream credential, an in-flight Terraform archive
URL), with no error until something later tries to use it. Generate each
with `openssl rand -hex 32` (two *different* values) before this
deployment ever holds real data. The same warning is repeated in
`values.yaml`'s comments and in this chart's post-install `NOTES.txt` —
it doesn't go away just because the deployment mechanism changed from
docker-compose to Helm.

Then:

```sh
kubectl port-forward svc/kurra 8080:80
curl -f http://localhost:8080/healthz
```

kurra bootstraps a default organization/tenant and a one-time admin
token the first time it starts against an empty database. The token is
never logged: it is written (mode 0600) to `/var/lib/kurra/bootstrap-admin-token`
in the pod that ran the bootstrap. Find that pod from the log line
(which names the file), then read the file right away — it lives on the
pod's filesystem and is lost if the pod is replaced:

```sh
kubectl logs -l app.kubernetes.io/name=kurra --prefix | grep "bootstrapped default organization"
kubectl exec <that-pod> -- cat /var/lib/kurra/bootstrap-admin-token
```

If it is lost before a real admin exists, `kubectl exec <pod> -- /bootstrapreset`
mints a new one. Use that token as a bearer token against every other route, or sign in
to the web console at `<kurra-url>/dashboard/` (always served).

## What's bundled vs. bring-your-own

**Nothing stateful is bundled here.** This is a very different framing
from `deploy/docker-compose.yml`, which bundles both `postgres:16` and
`rustfs/rustfs` — appropriate there because a single-VM self-hosted
install usually has *nothing else* running. A Kubernetes-target operator
has almost always already got a managed Postgres (RDS, Cloud SQL,
CloudNativePG) and a real object store (cloud S3/GCS, or an existing
MinIO/rustfs tenant) as part of their platform, so this chart takes
connection details for both via `secrets`/`env` values rather than
shipping a Bitnami postgresql/minio subchart dependency — that would
mean taking on their maintenance churn (including Bitnami's recent shift
toward a paid "Secure Images" tier for hardened image variants) for
infrastructure the target customer almost certainly already has
elsewhere. Do not assume parity with the docker-compose deployment on
this point — if you're looking for a batteries-included stack, use
`deploy/docker-compose.yml` instead, or stand up your own Postgres/S3
alongside this chart before installing it.

| Piece | This chart | docker-compose equivalent |
|---|---|---|
| Database | BYO — set `secrets.databaseURL` (or `secrets.existingSecret`) | Bundles `postgres:16` |
| Blob storage | BYO — each tenant registers its own bucket in kurra (see "Storage"); no chart values | Bundles `rustfs/rustfs`, which the admin then registers as a tenant bucket |
| TLS | Optional `tls.*` (kurra terminates in-process) or bring your own Ingress controller + `ingress.*` | Optional `KURRA_TLS_CERT_FILE`/`KEY_FILE` bind mount |
| Ingress controller | BYO — this chart's `templates/ingress.yaml` is declarative config for whatever controller you already run (nginx-ingress, Traefik, a cloud LB controller); none is installed by this chart | N/A (no ingress concept in plain compose) |

## Storage

kurra starts without any object storage configured, and the chart has no
storage values. Every tenant configures its own bucket — from the
console's Object storage screen, or with
`PUT /api/v1/tenants/{id}/bucket` followed by
`POST /api/v1/tenants/{id}/bucket/test-connection` — before anything
works for that tenant. Until then every fetch, publish and download for
it fails with HTTP 424. One bucket belongs to one tenant.

A bucket has an `endpoint` (what the kurra pod connects to, for example
an in-cluster RustFS service) and an optional `public_endpoint` (the
address presigned URLs are signed for, for example an ingress in front
of that service). `public_endpoint` must be https unless
`env.allowHTTPPublicEndpoint` is true.

By default every registry streams artifacts through kurra (delivery mode
`proxy`). A registry set to `redirect` answers large artifact files with
a 307 to a short-lived presigned URL; `env.presignTTL` sets how long
that URL is valid and `env.redirectMinBytes` the smallest artifact that
is redirected.

When using `secrets.existingSecret`, the Secret needs only
`KURRA_CREDENTIAL_ENCRYPTION_KEY`, `KURRA_URL_SIGNING_KEY` and
`KURRA_DATABASE_URL`.

## Hostname-addressed registries

Docker, Helm OCI and Terraform registries are served at
`<slug>.<registryListener.baseDomain>` by a second listener, disabled by
default:

```sh
helm install kurra deploy/helm/kurra \
  --set registryListener.enabled=true \
  --set registryListener.baseDomain=registry.example.com \
  --set registryListener.ingress.enabled=true \
  --set registryListener.ingress.tls[0].secretName=kurra-registry-tls \
  --set 'registryListener.ingress.tls[0].hosts[0]=*.registry.example.com'
```

This adds a second container port and Service port (`registryListener.targetPort`
and `registryListener.port`) and, with `registryListener.ingress.enabled`, a
wildcard-host Ingress (`*.<baseDomain>`). You supply wildcard DNS for the
base domain and a certificate that covers `*.<baseDomain>`: either in the
Ingress `tls` list, or set `registryListener.tls.secretName` so the listener
terminates TLS itself (the Ingress then needs a backend-protocol annotation
for your controller).

## TLS / Ingress

The `Service` (`ClusterIP` by default) always exists regardless of
Ingress. `ingress.enabled` is `false` by default; when you turn it on,
this chart renders a plain `networking.k8s.io/v1` `Ingress` resource —
it does not install or configure an ingress controller itself. Set
`ingress.className`, `ingress.hosts`, and `ingress.annotations` (e.g.
`cert-manager.io/cluster-issuer: letsencrypt-prod` if you run
cert-manager) to match your cluster. `ingress.tls[].secretName` must
reference a `kubernetes.io/tls` Secret that already exists — this chart
never manages certificates itself.

If you have no ingress controller or fronting load balancer at all,
kurra can terminate TLS in-process: set `tls.enabled: true` and
`tls.secretName` to an existing `kubernetes.io/tls` Secret (see
`values.yaml`'s `tls` block). Some TLS is not optional if you want
cookie-based sign-in to work — the session cookie is always `Secure` —
whether it terminates at your ingress or at kurra itself. With
`tls.enabled: true` the liveness and readiness probes use `scheme: HTTPS`
automatically (kubelet does not verify the certificate).

### Client addresses behind an ingress

Audit events, session records and per-IP limits record the client's
address. By default kurra trusts no proxy, so behind an ingress or load
balancer every client appears as the ingress's own address and a forwarded
header cannot make one up. Set `env.trustedProxies` (rendered as
`KURRA_TRUSTED_PROXIES`) to the IPs or CIDRs of the proxies in front of
kurra and their `X-Forwarded-For` is believed instead:

```yaml
env:
  trustedProxies:
    - 10.42.0.0/16
```

Only list proxies you operate; a trusted address can set any client IP.

The enterprise upstream-access allowlist (per-upstream client CIDRs) also
evaluates this client address: with trusted proxies configured it sees the
address the proxies vouch for, not the proxy's own. An allowlist that was
filled with the ingress's CIDR as a workaround stops admitting and must be
rewritten with the clients' CIDRs.

## OSV advisory data

`env.osvSyncEnabled` (rendered as `KURRA_OSV_SYNC_ENABLED`, default `true`)
keeps a local copy of the OSV advisory database current in every edition.
The first start downloads about 1.26 GB compressed across the fifteen
supported ecosystems (Ubuntu is the largest at 792 MB) and writes several GB
to the database; later runs fetch only changes, hourly. Set it to `false`
for an air-gapped cluster.

Each archive is spooled to `/tmp`, and up to four are processed in parallel
per replica. If you run with `readOnlyRootFilesystem: true`, back `/tmp`
with an `emptyDir` of several GB (at least the largest archive), and set a
memory request and limit under `resources`: the default `resources: {}`
sets none.

## EPSS exploit scores

`env.epssEnabled` (rendered as `KURRA_EPSS_ENABLED`, default `true`) keeps a
local copy of the FIRST.org EPSS exploit scores current in every edition. The
job checks every six hours and downloads one file of about 3 MB, from
`epss.empiricalsecurity.com` over HTTPS, only when a newer day is published.
Set it to `false` for an air-gapped cluster; advisories then carry no score.
To reload the same day's file (after restoring an empty table, say), run
`UPDATE epss_sync_state SET score_date = NULL, row_count = 0;` and use "run
now" on the `epss.sync` job. npm advisories get their score through the synced
OSV data, so they need `env.osvSyncEnabled` too.

## Known exploited vulnerabilities (CISA KEV)

`env.kevEnabled` (rendered as `KURRA_KEV_ENABLED`, default `true`) keeps a
local copy of CISA's Known Exploited Vulnerabilities catalogue current in every
edition. The job runs every four hours and downloads one JSON file of about
200 KB, from `www.cisa.gov` over HTTPS, and applies the whole catalogue. Set it
to `false` for an air-gapped cluster; entries already loaded keep showing, with a
stale notice after three days, and no new ones arrive. A truncated table is
refilled by the next run (or "run now" on the `kev.sync` job, where the Jobs
admin offers it); nothing needs resetting. npm advisories reach the catalogue
through the synced OSV data, so they need `env.osvSyncEnabled` too. See
`deploy/README.md` for the safeguards a run applies and how to clear a
legitimate large removal.

## Image tags

`ghcr.io/kurra-dev/kurra` **does not exist as a pullable image yet.**
This repo's `.github/workflows/ci.yml`/`release.yml` are wired to push
there but every run has been failing on an account-level GitHub Actions
billing block (unrelated to code), so no image has ever actually landed
in that registry. This chart is designed against it anyway
(`image.repository: ghcr.io/kurra-dev/kurra`, `image.tag` defaulting to
the chart's own `appVersion`) since it will exist once the billing issue
is resolved — the same posture `deploy/docker-compose.yml` already took
with its own `ghcr.io/kurra-dev/kurra:${KURRA_IMAGE_TAG:-latest}`
reference. Until then, `helm lint`/`helm template` don't need a pullable
image at all, and a real `helm install` needs either a locally-built
image loaded into your cluster (`kind load docker-image`, or push to a
registry your cluster can reach) with `image.pullPolicy: Never` — see
"Verification" below for exactly how this chart's own smoke test did
that — or your own mirror of a locally-built image.

Once real images exist, pin `image.tag` to a specific `vX.Y.Z` release
tag for anything but a quick trial, so an upgrade is a deliberate values
change, not whatever the chart's `appVersion` happens to default to.

For an immutable reference, also set `image.digest` (`sha256:...`); the
image renders as `repository:tag@digest`. Verify the signature before
pinning a digest — see `deploy/README.md`'s "Verifying the image".

## Telemetry

kurra reports pseudo-anonymous product-usage telemetry to
`telemetry.kurra.dev` once a day by default — see
`deploy/README.md`'s "Telemetry" section and the telemetry design
for exactly what's sent and why. Set `KURRA_TELEMETRY=disabled` via
`extraEnv` to turn it off:

```yaml
extraEnv:
  - name: KURRA_TELEMETRY
    value: disabled
```

## Enterprise

This chart deploys the OSS image only. Enterprise self-hosted deployment
is a separate, privately-distributed path not covered here.

## Upgrading

```sh
helm upgrade kurra deploy/helm/kurra -f my-values.yaml
```

Database migrations run automatically at kurra's own startup, under a
real Postgres advisory-style lock (`internal/db/migrate.go`) — safe for
multiple replicas to start concurrently during a rolling upgrade, no
separate migration Job needed (see the repo root `CLAUDE.md` and
the Helm chart design decision 2).

The readiness probe calls `/readyz`, which exists from the kurra release the
chart's `appVersion` names. Upgrade the chart and the image together. A newer
chart with an older `image.tag` answers 404 on `/readyz`, so the new pods never
become ready and the rollout stalls (the old pods keep serving); set
`probes.readiness.path: /healthz` to run the older image.

## Shutdown

On SIGTERM kurra drains requests and lets running background jobs finish for
up to `shutdown.timeout` seconds (default 25, passed as
`KURRA_SHUTDOWN_TIMEOUT`, at least 10). The chart sets the pod's
`terminationGracePeriodSeconds` to `lifecycle.preStop.sleepSeconds +
shutdown.timeout + 8`; a grace period you override by other means must stay at
least that long, or Kubernetes kills the pod mid-drain.

## Verification

`helm lint` and `helm template` (rendering default values, an
`ingress.enabled` values set, and a `secrets.existingSecret` values set)
all pass. This chart has also been **smoke-tested against a local `kind`
cluster** — a real `helm install` into an isolated `kind` cluster, wired
to a throwaway in-cluster Postgres and rustfs (test scaffolding, not
part of this chart), confirming the pod starts non-root as uid/gid
10001, `/healthz` returns 200, and the bootstrap admin-token file exists. It has **not** been tested against a real production cluster,
a real cloud-managed Postgres/S3, or a real ingress controller —
treat those integration points as reviewed-by-design, not yet
field-verified.
