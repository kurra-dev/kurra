# kurra Helm chart

A Helm chart for self-hosted kurra on Kubernetes. By default it also runs
a single-node Postgres and S3-compatible store (rustfs) so a trial install
needs nothing else; for production you bring a managed Postgres and real
object storage instead (see "What's bundled vs. bring-your-own"). This chart
is the supported deployment; `deploy/README.md` covers what runs around it.

## Prerequisites

- Kubernetes 1.23+ (this chart's Ingress template uses the
  `networking.k8s.io/v1` API, stable since 1.19)
- Helm 3.8+ (to install from an OCI registry)
- To use the bundled Postgres and rustfs: a default StorageClass (they
  ask for persistent volumes). To bring your own: a reachable PostgreSQL
  database and an S3-compatible bucket for each tenant — see
  "What's bundled vs. bring-your-own" and "Storage" below.

## Quickstart

Each kurra release `vX.Y.Z` publishes this chart, signed, as
`oci://ghcr.io/kurra-dev/charts/kurra` version `X.Y.Z`, with its image
defaulting to `ghcr.io/kurra-dev/kurra:vX.Y.Z` (see "Verifying the chart" in
`deploy/README.md`).

Trial install with the bundled Postgres and rustfs (only the two keys are
required; see the warning below about them):

```sh
helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version X.Y.Z \
  --set secrets.credentialEncryptionKey=$(openssl rand -hex 32) \
  --set secrets.urlSigningKey=$(openssl rand -hex 32)
```

Production install with your own Postgres and object storage:

```sh
helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version X.Y.Z \
  --set postgresql.enabled=false --set rustfs.enabled=false \
  --set secrets.databaseURL="postgres://user:pass@my-postgres-host:5432/kurra?sslmode=require" \
  --set secrets.credentialEncryptionKey=$(openssl rand -hex 32) \
  --set secrets.urlSigningKey=$(openssl rand -hex 32)
```

From a clone, use `deploy/helm/kurra` in place of the OCI reference and
`--set image.tag=vX.Y.Z` in place of `--version`.

Or write those into a values file and `helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version X.Y.Z -f my-values.yaml`
— see `values.yaml`'s comments for the full, documented schema; every
value is explained inline there.

**Do not skip `secrets.credentialEncryptionKey`/`secrets.urlSigningKey`.**
Both are required: the chart refuses to render when either is empty
(unless `secretConfigFile.existingSecret` is set). Generate each with
`openssl rand -hex 32` (two *different* values) and keep them the same
across upgrades — a changed key permanently breaks every secret encrypted
under the old one (a tenant's stored upstream credential, an in-flight
Terraform archive URL), with no error until something later tries to use
it. The same note is repeated in `values.yaml`'s comments and in this
chart's post-install `NOTES.txt`.

**Service account token.** kurra makes no Kubernetes API calls, so the
pod does not mount the service account token by default
(`serviceAccount.automountToken: false`, applied to both the
ServiceAccount and the pod; the bundled rustfs follows via
`rustfs.serviceAccount.automount: false`, and the bucket hook Job never
mounts it). Set `serviceAccount.automountToken=true` only if a sidecar or
injected integration needs the API token.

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
mints a new one and revokes the previous one, so clients still holding the old token
get `401` until they're given the new one. Use that token as a bearer token against the admin API; package routes take it the way
their client sends it (see [deploy/README.md](../../README.md)). The web
console at `<kurra-url>/dashboard/` (always served) doesn't take it: signing in there
needs `auth.mode` set in the config file and an `https://` base URL (see
[deploy/README.md](../../README.md)).

## Config file

`configFile` and `secretConfigFile.values` hold a kurra config file (see
`deploy/README.md`'s "Configuration file" and `deploy/kurra.example.yaml` for
the keys). The chart renders the first into a ConfigMap and the second into a
Secret, mounts both and points `KURRA_CONFIG_FILE` at them, the secret one
last. `secretConfigFile.existingSecret` uses a Secret you manage instead; its
`secretConfigFile.key` (default `config.yaml`) holds the file. A change to
either value rolls the pods; a change inside an existing Secret needs a
rollout of its own.

```yaml
configFile:
  auth:
    session:
      idle_timeout: 8h
    github:
      client_id: Iv1.0123456789abcdef
      join:
        orgs: [acme]
secretConfigFile:
  values:
    auth:
      github:
        client_secret: "..."
```

The chart sets no `KURRA_*` variable of its own except `KURRA_CONFIG_FILE`:
every setting is in these two files. It fills in the settings tied to its
other values (`spool`, `homebrewMetadata`, `shutdown`, `tls`,
`registryListener`) itself, and refuses to render when `configFile` sets one
of those keys; set it through that value instead. `secrets` fills in the
secret file's `security.*` keys and `database.url`. A variable given through
`extraEnv` still works and wins over the files (kurra logs a warning naming
it), but every setting has a key in `configFile`.

With `secretConfigFile.existingSecret`, that Secret's file must hold the
three settings `secrets` would provide itself:

```yaml
security:
  credential_encryption_key: "..."   # openssl rand -hex 32
  url_signing_key: "..."             # openssl rand -hex 32, a different value
database:
  url: postgres://user:pass@my-postgres-host:5432/kurra?sslmode=require
```

A pod that fails to start on a bad file is avoidable: check the values
first with the image itself, for example
`docker run --rm -v "$PWD:/c" ghcr.io/kurra-dev/kurra config check /c/config.yaml`
on the file `helm template ... --show-only templates/configfile.yaml`
renders.

## What's bundled vs. bring-your-own

**The bundled Postgres and rustfs are for evaluation and small installs.**
Both are on by default, one replica each, with no backups. For production,
set `postgresql.enabled=false` and `rustfs.enabled=false` and use a managed
Postgres (RDS, Cloud SQL, CloudNativePG, ...) and real object storage.

| Piece | Default | Bring your own |
|---|---|---|
| Database | the upstream [groundhog2k/postgres](https://github.com/groundhog2k/helm-charts/tree/master/charts/postgres) chart (official `postgres` image, a StatefulSet, 8Gi volume), values under `postgresql:` | `postgresql.enabled=false` and `secrets.databaseURL` (or `database.url` in `secretConfigFile.existingSecret`) |
| Blob storage | the upstream [rustfs](https://docs.rustfs.com/installation/cloud-native/helm-chart) chart in standalone mode (20Gi data volume), values under `rustfs:`; the chart creates the bucket | `rustfs.enabled=false`; each tenant registers its own bucket (see "Storage") |
| TLS | Optional `tls.*` (kurra terminates in-process) or bring your own Ingress controller + `ingress.*` | same |
| Ingress controller | none installed; `templates/ingress.yaml` is declarative config for whatever controller you run (Traefik, a cloud LB controller, ...) | same |

Every value of the two upstream charts can be set under `postgresql:` and
`rustfs:`. This chart changes only what its defaults need: Postgres gets a
persistent volume (upstream uses an `emptyDir`, which loses the data on a
restart), and rustfs runs in standalone mode on the cluster's default
StorageClass with a useful volume size and no Ingress (upstream defaults to
a 4-node distributed layout on `local-path`, which exists only on k3s and
kind). The packaged upstream charts are vendored in `charts/` so installing
from a clone works offline; `make helm-deps` refreshes them from the
versions pinned in `Chart.yaml`.

**Credentials.** The bundled pieces read their passwords from two Secrets,
`kurra-postgresql-credentials` and `kurra-rustfs-credentials` (the names
are values: `postgresql.settings.existingSecret`, `rustfs.secret.existingSecret`).
If a Secret does not exist the chart creates it with a random password
(`bundledCredentials.postgresPassword` / `rustfsAccessKey` / `rustfsSecretKey`
set fixed values instead); if it exists, the chart uses it. A Secret you
created is never modified, and the generated ones survive `helm uninstall`
along with the data volumes, so reinstalling under the same release name
and namespace opens the old data. This works because the chart looks the
Secret up in the cluster, so it only holds when Helm talks to the cluster:
under `helm template`, and in **Argo CD** (which renders with it), the
passwords would be regenerated on every render and kurra would lose its
database. Set `bundledCredentials.*`, or create the Secrets yourself and
set `bundledCredentials.generate=false`. The two kurra keys
(`secrets.credentialEncryptionKey`, `secrets.urlSigningKey`) are never
generated, because losing them fails silently.

**Operations.** There are no backups and one replica of each. Postgres
major-version upgrades are a dump and restore (upstream says the same);
pin `postgresql.image.tag`. To delete the data after an uninstall, remove
the PVCs and the two Secrets (the install notes print the commands).

## Storage

kurra starts without any object storage configured. Every tenant
configures its own bucket — from the console's Object storage screen, or
with `PUT /api/v1/tenants/{id}/bucket` followed by
`POST /api/v1/tenants/{id}/bucket/test-connection` — before anything
works for that tenant. Until then every fetch, publish and download for
it fails with HTTP 424. One bucket belongs to one tenant.

With the bundled rustfs the chart creates the bucket (`rustfsBucket.name`,
default `kurra`) but does not register it: that is the tenant's own
setting. As a signed-in organization owner, enter these in the Storage
screen (the install notes print them): endpoint
`http://<release>-rustfs-svc:9000`, the bucket, region `us-east-1`, the
access and secret key from the `kurra-rustfs-credentials` Secret,
path-style addressing on, and **allow private endpoint** on, because the
in-cluster address is private. Only an organization owner can approve a
private endpoint, and that needs a GitHub or SSO sign-in; a headless
cluster with neither can only use the operator-wide
`configFile.security.allow_private_upstreams` switch with the bootstrap token (do not use it
in production).

A bucket has an `endpoint` (what the kurra pod connects to, for example
an in-cluster RustFS service) and an optional `public_endpoint` (the
address presigned URLs are signed for, for example an ingress in front
of that service). Without a `public_endpoint` kurra never presigns, and
every download streams through kurra. `public_endpoint` must be https
unless `configFile.delivery.allow_http_public_endpoint` is true.

By default every registry streams artifacts through kurra (delivery mode
`proxy`). A registry set to `redirect` answers large artifact files with
a 307 to a short-lived presigned URL; `configFile.delivery.presign_ttl` sets
how long that URL is valid and `configFile.delivery.redirect_min_bytes` the
smallest artifact that is redirected.

## Hostname-addressed registries

Docker, Helm OCI and Terraform registries are served at
`<slug>.<registryListener.baseDomain>` by a second listener, disabled by
default:

```sh
helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version X.Y.Z \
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
for your controller). Set `registryListener.port` to something other than
443 (for example 8443) when the listener is plain HTTP: Traefik treats a
Service port of 443 as HTTPS and would speak TLS to it, answering 500.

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
header cannot make one up. Set `configFile.server.trusted_proxies` to the
IPs or CIDRs of the proxies in front of kurra and their `X-Forwarded-For` is
believed instead:

```yaml
configFile:
  server:
    trusted_proxies:
      - 10.42.0.0/16
```

Only list proxies you operate; a trusted address can set any client IP.

The enterprise upstream-access allowlist (per-upstream client CIDRs) also
evaluates this client address: with trusted proxies configured it sees the
address the proxies vouch for, not the proxy's own. An allowlist that was
filled with the ingress's CIDR as a workaround stops admitting and must be
rewritten with the clients' CIDRs.

## OSV advisory data

`configFile.advisories.osv.sync_enabled` (default `true`)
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

The enterprise image also syncs the Wolfi, Chainguard and Bitnami OSV
families, to check the packages of cached container images: about 1.5 GB
more to download and about 6 GB more in the database, and Chainguard's
archive (about 1.2 GB) becomes the largest one in `/tmp`. Choose them with
`configFile.advisories.osv.image_families` (a list from `Wolfi`,
`Chainguard` and `Bitnami`, or `none`; all three when unset). See the
deploy README's "OSV advisory data" section.

## EPSS exploit scores

`configFile.advisories.epss.enabled` (default `true`) keeps a
local copy of the FIRST.org EPSS exploit scores current in every edition. The
job checks every six hours and downloads one file of about 3 MB, from
`epss.empiricalsecurity.com` over HTTPS, only when a newer day is published.
Set it to `false` for an air-gapped cluster; advisories then carry no score.
To reload the same day's file (after restoring an empty table, say), run
`UPDATE epss_sync_state SET score_date = NULL, row_count = 0;` and use "run
now" on the `epss.sync` job. npm advisories get their score through the synced
OSV data, so they need `configFile.advisories.osv.sync_enabled` too.

## Known exploited vulnerabilities (CISA KEV)

`configFile.advisories.kev.enabled` (default `true`) keeps a
local copy of CISA's Known Exploited Vulnerabilities catalogue current in every
edition. The job runs every four hours and downloads one JSON file of about
200 KB, from `www.cisa.gov` over HTTPS, and applies the whole catalogue. Set it
to `false` for an air-gapped cluster; entries already loaded keep showing, with a
stale notice after three days, and no new ones arrive. A truncated table is
refilled by the next run (or "run now" on the `kev.sync` job, where the Jobs
admin offers it); nothing needs resetting. npm advisories reach the catalogue
through the synced OSV data, so they need `configFile.advisories.osv.sync_enabled` too. See
`deploy/README.md` for the safeguards a run applies and how to clear a
legitimate large removal.

## Image tags

`ghcr.io/kurra-dev/kurra` **does not exist as a pullable image yet.**
This repo's `.github/workflows/release.yml` is wired to push there on a
release tag, but every run has been failing on an account-level GitHub Actions
billing block (unrelated to code), so no image has ever actually landed
in that registry. This chart is designed against it anyway
(`image.repository: ghcr.io/kurra-dev/kurra`, `image.tag` defaulting to
the chart's own `appVersion`) since it will exist once the billing issue
is resolved. Until then, `helm lint`/`helm template` don't need a pullable
image at all, and a real `helm install` needs either a locally-built
image loaded into your cluster (`kind load docker-image`, or push to a
registry your cluster can reach) with `image.pullPolicy: Never` — see
"Verification" below for exactly how this chart's own smoke test did
that — or your own mirror of a locally-built image.

A published chart's `appVersion` is the release it is tagged with, so its
image defaults to that release's and upgrading the chart upgrades kurra.
Installed from a clone, the chart's `appVersion` is a placeholder: pin
`image.tag` to a specific `vX.Y.Z` release tag.

For an immutable reference, also set `image.digest` (`sha256:...`); the
image renders as `repository:tag@digest`. Verify the signature before
pinning a digest — see `deploy/README.md`'s "Verifying the image".

## Telemetry

Kurra reports no usage unless you enable it. To opt in to the daily usage
report (see [`docs/telemetry.md`](../../../docs/telemetry.md) for exactly what
it contains):

```yaml
configFile:
  telemetry: enabled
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

On SIGTERM kurra first answers 503 on `/readyz` but keeps accepting and
serving for `shutdown.acceptGrace` seconds (default 5, passed as
`KURRA_SHUTDOWN_ACCEPT_GRACE`), closing every connection after its response:
the Service and the ingress take a moment to drop a terminating pod, and a
connection they send it meanwhile is served rather than refused, while a
client's next request opens a new connection that lands on another pod. Then
kurra stops accepting connections and drains:

- requests in flight, downloads above all, get up to `shutdown.drainTimeout`
  seconds (default 300, passed as `KURRA_SHUTDOWN_DRAIN_TIMEOUT`) before their
  connections are reset. npm, Go, Maven, Terraform and apk fail on a cut body
  instead of resuming it (see
  [delivery mode](../../../docs/delivery-mode.md#rotating-pods-during-a-download)),
  so this is long enough for a large artifact to a slow client;
- running background jobs get `shutdown.timeout` seconds (default 25, passed as
  `KURRA_SHUTDOWN_TIMEOUT`, at least 10), the last 5 kept for final writes and
  closing the database; after a drain that runs longer, the final writes still
  get 5 seconds;
- the metrics and River UI listeners keep the short window, `shutdown.timeout`
  less 5 seconds.

The pod exits as soon as everything is done, so a pod with nothing in flight
still stops within seconds; only a pod serving long downloads stays
`Terminating` for up to the drain timeout. `shutdown.drainTimeout: 0` gives
requests `shutdown.timeout` less 5 seconds instead, the behaviour before the
drain had its own budget. The grace comes before both windows, not out of
them. The chart sets the pod's `terminationGracePeriodSeconds` to
`lifecycle.preStop.sleepSeconds + shutdown.acceptGrace + max(shutdown.timeout,
shutdown.drainTimeout + 5) + 8` (318 by default); a grace period you override
by other means must stay at least that long, or Kubernetes kills the pod
mid-drain and the final writes (usage, access counts) are lost with it.

A long drain makes node drains (`kubectl drain`, cluster autoscaler scale-down,
node upgrades) wait for terminating kurra pods too, and during a rollout old
pods that still serve downloads hold their resources next to the new ones.
Lower `shutdown.drainTimeout` if that matters more than the downloads.

`lifecycle.preStop.sleepSeconds` defaults to 0 because the accept grace does
the same job better: during a pre-stop sleep kurra has not been told to stop,
so it still reports ready and keeps connections alive, and its idle ones are
not closed until the listener stops. The two add up, so set one or the other.

Keep an ingress's upstream keep-alive timeout below kurra's
`KURRA_HTTP_IDLE_TIMEOUT` (120 seconds; nginx and AWS ALB use 60, Traefik 90),
or the ingress may reuse a connection kurra has just closed and answer 502.

Leave the ingress's read timeout for request bodies unset or long: an absolute
limit (Traefik's `respondingTimeouts.readTimeout`, 60 seconds by default) cuts
any upload that takes longer as a whole. kurra bounds stalled uploads itself:
a body that sends nothing for `KURRA_HTTP_BODY_IDLE_TIMEOUT` (60 seconds) fails,
and `KURRA_HTTP_BODY_MIN_RATE` can add a floor on its rate.

## Ingress buffering and timeouts

kurra tells a buffering proxy, per response, whether it may buffer an artifact
body, with the `X-Accel-Buffering` header. nginx and ingress-nginx honour it;
other proxies ignore it.

| Response | `X-Accel-Buffering` | Why |
|---|---|---|
| A mirror artifact checked whole before its first byte: a cache hit, or a miss once committed to storage (read back from the pod's spool) | `yes` | kurra checked the bytes whole before the first one left; nginx can take the body as fast as kurra sends it and feed a slow client itself, so the pod is free sooner and a rollout does not cut what nginx already holds |
| A hosted file (whole or ranged), a console download | `yes` | the same |
| A tailed mirror miss (a large file whose client checks its digest, read while its fill runs) | `no` | kurra sends the body before the fill's checks end and cuts the connection when one fails; nginx must pass the body on as it arrives so the client sees the cut, and kurra then sends at the client's pace |
| Anything else (metadata, errors, `HEAD`, redirects, uploads) | not sent | the proxy's own setting applies |

Recommended ingress-nginx annotations on kurra's Ingress (`ingress.annotations`,
and `registryListener.ingress.annotations` for hostname-addressed registries):

```yaml
nginx.ingress.kubernetes.io/proxy-buffering: "off"          # the default; kurra's header turns it on per response
nginx.ingress.kubernetes.io/proxy-max-temp-file-size: "4096m" # how much of a buffered body may spill to the controller's disk (1024m by default); past it nginx streams the rest
nginx.ingress.kubernetes.io/proxy-request-buffering: "off"  # stream uploads to kurra as they arrive; kurra bounds stalled bodies itself
nginx.ingress.kubernetes.io/proxy-body-size: "0"            # no limit (1m by default rejects most publishes); kurra applies its own
nginx.ingress.kubernetes.io/proxy-read-timeout: "600"       # a cache_first miss sends nothing until the upstream fetch is stored
nginx.ingress.kubernetes.io/proxy-send-timeout: "600"
```

`proxy-read-timeout` is the longest kurra may go without sending: set it above
the slowest upstream fetch of a large artifact you expect, since a
`cache_first` miss is fetched whole before its first byte. A rolled ingress
controller has a drain of its own: give it one at least as long as kurra's
`shutdown.drainTimeout` (ingress-nginx's `worker-shutdown-timeout` config
option, 240s by default, and the controller pod's
`terminationGracePeriodSeconds` above it), or downloads are cut there instead.

## Memory limit

Set a memory limit under `resources` (the default `resources: {}` sets none).
At start kurra reads its container's cgroup memory limit and sets the Go
runtime's soft memory limit to a share of it, `server.memory_limit_ratio`
(default 0.85; set it in `configFile`). The garbage collector then works harder
as the heap nears the limit, instead of letting a burst of large requests take
the heap to about twice its live size and the pod past its limit, where it is
OOM-killed. The start-up log line `go memory limit set from the container's
memory limit` shows the value. Without a container limit nothing is set. A
`GOMEMLIMIT` in `extraEnv` always wins, and a ratio of 0 turns this off.

The limit also sizes how many cold artifact fills a pod keeps open at once,
toward every upstream host from every tenant together. A fill sent to the
bucket from memory (`KURRA_FILL_DIRECT_MAX`; still checked before it commits,
and unrelated to the retired `direct` fetch mode) holds three parts of
`KURRA_STORAGE_PART_SIZE_BYTES` (5 MiB), and those take an eighth of the Go
memory limit; a fill held on the spool holds about 512 KiB, and those take
the rest of half of it (`KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL`): 3 and 348 for a
512Mi limit, 16 and 64 with no limit, and at most 1024. The slots are shared
between tenants by fair queuing (`KURRA_UPSTREAM_FAIR_QUEUING`, on by
default): while there are two or more tenants, a tenant's fills take at most
half of a host and half of the pod, and a fill past a cap waits its tenant's
turn for up to `KURRA_UPSTREAM_QUEUE_WAIT`. Refused, or after the wait, it is
answered `503` with a `Retry-After` of the wait or its tenant's measured turn
if longer, spread so the clients refused together come back apart. The
start-up log lines `upstream in-flight caps per replica` and `cold fill limits
per replica` show the values; set them in `configFile` to override them (`0`
turns the in-flight cap off), and `KURRA_UPSTREAM_HOST_LIMITS` to give single
hosts their own caps and rate. The per-host upstream cap is per pod as well,
so each replica added opens up to that many more calls toward an upstream
unless the host has a `cluster_max_inflight`; the upstream rate limit, shared
by every pod when Valkey is configured, is the cluster-wide politeness
control.

## Scaling out

A cold file is fetched once per pod that is asked for it, and its waiting
clients are woken together once it is stored, so the cost of a burst of cold
files grows with the files, not the clients asking for them, as long as each
file's requests reach one pod. `ingress.hashRouting` (on by default) makes
ingress-nginx send every request for one path to one pod; with another
controller, give it a consistent hash on the request path (see
[Routing and affinity](../../README.md#routing-and-affinity)). Without it, a file
a CI fleet pulls through N pods is fetched from the upstream up to N times.
The licensed fetch lease does the same across pods without help from the
ingress. Scale replicas on the sum of `cache.fill.active` per pod (the fills
open on it), and watch `cache.refused` (by reason) and
`cache.upstream_inflight.queued` for a pod that is short of slots or spool.

## Spool

A cold artifact is written once to the pod's spool as it arrives from the
upstream: its checks read it there, its parts are uploaded to the bucket from
it, and once every check has passed and the object is committed, every client
waiting for it is served from it (a file of 256 KiB or less stays in memory
unless a check reads it from disk). The chart mounts a disk-backed `emptyDir` for
it at `spool.mountPath` (`/var/spool/kurra`, passed as `KURRA_SPOOL_DIR`) with
`spool.sizeLimit` (default `6Gi`). It is never `medium: Memory`: tmpfs pages
count against the pod's memory limit and cannot be reclaimed, so a spool there
competes with the Go heap.

`spool.budgetBytes` (default 4 GiB, passed as `KURRA_SPOOL_BUDGET_BYTES`) is
what the files being fetched and checked may take between them, counting the
capacity of their memory buffers as well as what is on disk.
`spool.serveBudgetBytes` (default 1 GiB, `KURRA_SPOOL_SERVE_BUDGET_BYTES`) is
what committed files may take while their clients read them: a file with no
room there is read from the bucket instead, and a client that has read for
30s, or reads while it is past four fifths full, reads the rest from the
bucket. Keep the two together below `spool.sizeLimit`, or the volume fills and
Kubernetes evicts the pod; the chart refuses to render budgets at or above a
`sizeLimit` given in `Mi` or `Gi`. A fill waits up to `KURRA_SPOOL_WAIT` (5s)
for room, the ones already running before new ones, and one tenant holding
half the budget takes more only while a quarter is free when other tenants
want some. After that, a file whose checks read its bytes (a content
verifier, a package's own metadata, a build attestation) is answered `503`
with `Retry-After`, and one whose checks do not read its bytes (a container
layer, held to its digest) goes to the bucket from a few parts held in memory
instead, before its first byte when the upstream says its size.
`spool.maxFileBytes` (default 1 GiB, `KURRA_SPOOL_MAX_FILE_BYTES`) is the
largest file spooled whole; a larger one is stored without a local copy, so
it is not checked on its bytes. Watch `cache.spool.bytes`,
`cache.spool.refused` and `cache.spool.write.duration` to size them.

## Verification

`make helm-lint` lints and renders every values set in `ci/` (bundled,
bundled with fixed credentials, bring-your-own, ingress, TLS, multi-replica,
pre-stop, existing Secret, drain off), asserts the sets in `ci/fail/` refuse
to render, and checks the derived `terminationGracePeriodSeconds`. The bundled install has also been **run on a local `kind` cluster**:
a fresh install with only the two keys comes up with kurra, Postgres and
rustfs ready and no restarts; the bucket is created; a bucket registered by
hand stores an npm package; `helm upgrade` with the same values keeps the
generated credentials and rolls nothing; deleting the Postgres pod keeps the
data; `helm uninstall` leaves the volumes and Secrets and a reinstall under
the same name reuses them with the data intact; and Secrets created before
the install are used and left untouched. It has **not** been tested against a
real production cluster, a managed Postgres or cloud object storage, a
namespace enforcing the `restricted` Pod Security Standard, or Argo CD (where
the generated credentials need the care described above).
