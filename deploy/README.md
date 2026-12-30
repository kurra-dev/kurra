# Self-hosted deployment

To run the release binary on a VM instead, follow
[`docs/aws-quickstart.md`](../docs/aws-quickstart.md) (EC2, RDS and S3) or
[`docs/gcp-quickstart.md`](../docs/gcp-quickstart.md) (Compute Engine, Cloud
SQL and Cloud Storage), both under systemd; the steps carry over to any Linux
host.

kurra is deployed with its Helm chart, [`helm/kurra`](helm/kurra/README.md):
kurra itself, and by default a single-node Postgres and rustfs (an
S3-compatible store you register as a tenant's bucket — kurra has no
local-disk storage backend) for a trial install. This page covers what runs
around the chart: storage, upstream load, advisory data, TLS, hostname
routing, the image, telemetry and metrics. For local development instead,
see the repo root's [`README.md`](../README.md) and
[`kind/README.md`](kind/README.md).

## Prerequisites

- A Kubernetes cluster (1.23+) and `helm`
- An ingress controller that terminates TLS (see "TLS")

## Quickstart

Each release `vX.Y.Z` publishes the chart as
`oci://ghcr.io/kurra-dev/charts/kurra` version `X.Y.Z`, with its image
defaulting to that release's (verify it first: see
[Verifying the chart](#verifying-the-chart)):

```sh
helm install kurra oci://ghcr.io/kurra-dev/charts/kurra --version X.Y.Z \
  -n kurra --create-namespace \
  --set-string configFile.server.base_url=https://kurra.example.com \
  --set-string secrets.credentialEncryptionKey="$(openssl rand -hex 32)" \
  --set-string secrets.urlSigningKey="$(openssl rand -hex 32)"
```

The chart configures kurra through its config file (a ConfigMap and a
Secret; see the chart README's "Config file"). Set, at minimum:

- `KURRA_CREDENTIAL_ENCRYPTION_KEY` and `KURRA_URL_SIGNING_KEY` (the two
  `secrets.*` values above, or `security.*` in your own
  `secretConfigFile.existingSecret`) — two different
  values. **Do not skip this.** Both default to a random-per-process key if
  left unset, and every new pod — a crash, an upgrade, a rollout — starts a
  process that silently mints a new one, permanently breaking every secret
  the previous process had encrypted (a tenant's stored upstream credential,
  an in-flight Terraform archive URL). There is no error until something
  later tries to use the now-broken secret.
- `configFile.server.base_url`, the address clients and the console use.
- The database and storage credentials, bundled or your own; see the chart's
  README.

Wait for the release to become ready, then:

```sh
curl -f https://kurra.example.com/healthz
```

kurra bootstraps a default organization/tenant and a one-time admin token
the first time it starts against an empty database. The token is never
logged: its plaintext is written to a file (mode 0600, owned by the
container user) inside the pod, at `/var/lib/kurra/bootstrap-admin-token`
unless you set `KURRA_BOOTSTRAP_TOKEN_FILE` (`bootstrap.token_file`). That
path is the container image's own setting: the release binary run outside the
image writes `./bootstrap-admin-token`, relative to its working directory,
unless the setting says otherwise. Read it right away, because the file lives
on that pod's filesystem and goes away with it:

```sh
kubectl -n kurra exec deploy/kurra -- cat /var/lib/kurra/bootstrap-admin-token
```

The log line `bootstrapped default organization/tenant` names the file
(`token_file`) and when the token expires (`KURRA_BOOTSTRAP_TOKEN_TTL`, 24h;
it also stops working as soon as an attributed admin token exists). If the
token is lost or expired before a real admin exists, mint a new one with
`kubectl -n kurra exec deploy/kurra -- /bootstrapreset` (and read the file
from the same pod). That revokes the previous bootstrap token, if it was still
live, and says so: anything configured with it gets `401` until it is given
the new one. Use the token as a bearer token against the admin API. Package
routes take it the way their client sends it: most accept a bearer token or
the HTTP Basic password (any username), npm a bearer token only, Cargo the
bare token as the `Authorization` header, and PyPI, apt, RPM and Alpine the
Basic password only:

```sh
curl -H "Authorization: Bearer <token>" https://kurra.example.com/npm/npmjs/left-pad
```

The token doesn't sign in to the web console at
`https://kurra.example.com/dashboard/` (always served, built into the
image). The console needs a sign-in method (`auth.mode`: `github`, or `oidc`
or `saml` in the enterprise build; see `docs/oidc/github/README.md`) and an
`https://` base URL, because its session cookie is always `Secure`. Under
GitHub, the first account to sign in becomes the organization's owner and an
admin of the default tenant; under SSO the owner comes from
`auth.mapping.org_roles`. Creating a second tenant needs that owner: the
bootstrap token can't.

Addresses under the console's old path, `/dashboard-new/`, redirect to the
same address under `/dashboard/`.

The name `bootstrap-admin` is reserved for that one token: creating a
personal token or a service-principal token under it, in any letter case,
is refused with `422`. A personal token a user created under that name
before this rule is left as it is (it is an ordinary attributed token and
the bootstrap logic ignores it), but it is misleading in token lists and
audit rows. List the live ones and revoke or recreate them under another
name:

```sql
SELECT id, tenant_id, created_by FROM api_tokens
WHERE lower(btrim(name)) = 'bootstrap-admin' AND created_by IS NOT NULL AND revoked_at IS NULL;
```

## Configuration file

Every `KURRA_*` setting this guide names can also go in a YAML config file.
[`kurra.example.yaml`](kurra.example.yaml) lists every key, nested by area,
with what it does, its default and the variable it stands for, for example:

```yaml
version: 1
server:
  base_url: https://kurra.example.com
  trusted_proxies: [10.42.0.0/16]
database:
  max_open_conns: 32
auth:
  session:
    idle_timeout: 8h
```

- `KURRA_CONFIG_FILE` names the file. A comma-separated list of files is
  merged in order, a later file winning key by key, which keeps secrets in a
  file of their own. It can only be set as a variable.
- `version` is the file's format, `1` today. It may be left out; a file of
  any other version is refused, so a later format change cannot be misread.
- A variable that is set and not empty wins over the file, so existing
  deployments keep working unchanged; kurra logs a warning at start naming
  each file setting a variable overrides. A key set to `null` (or left
  empty) is unset.
- A list setting takes a YAML list (or the comma-separated string), and
  `upstream.host_limits` takes a mapping in place of its JSON.
- kurra refuses to start when a file is missing, is not valid YAML, sets a
  key it does not know, or holds a value that does not parse (a duration
  such as `6 hours`, a number such as `2OO`): nothing in a file silently
  falls back to a default. A message names the variable and the key in the
  file. The same bad value in a variable keeps its old behaviour, the
  default with a warning at start.
- A key a later release stops reading is a warning, not an error, so an
  upgrade never fails on a file that still sets it.
- The file is read at start; restart kurra to apply a change. The Helm chart
  does this for you (see its `configFile` and `secretConfigFile` values).

`kurra config` checks and explains a configuration without starting the
server or connecting to anything, for example in CI before rolling out a
ConfigMap:

```sh
kurra config check config.yaml secret.yaml  # exit 1 and the problems, or "ok"
kurra config print config.yaml              # every setting, its value, and env, file or default; secrets hidden
kurra config example                        # the reference file, for this build (the enterprise image adds its settings)
```

Files on the command line are used in place of `KURRA_CONFIG_FILE`;
variables in the environment apply as they would at start.

## What's bundled vs. bring-your-own

| Piece | Bundled default | Swap for |
|---|---|---|
| Database | The chart's single-node Postgres (`postgresql.enabled`) | Any managed Postgres — set `KURRA_DATABASE_URL` (`secrets.databaseURL`) and turn the bundled one off. Pure env-var change. |
| Blob storage | The chart's rustfs (`rustfs.enabled`) — RustFS, AWS S3 and Google Cloud Storage are the storage backends kurra supports | An AWS S3 or Google Cloud Storage bucket — register it as the tenant's bucket and turn the bundled one off. See [docs/storage.md](../docs/storage.md). |
| TLS | None bundled | See below. |

Each kurra process keeps a pool of database connections for requests,
bounded by these settings. Background ingestion (12 connections) and the job
queue keep their own. Keep the open cap times the number of replicas, plus
those, below the server's `max_connections`.

| Variable | Default | What it does |
|---|---|---|
| `KURRA_DB_MAX_OPEN_CONNS` | `64` | Most connections the request pool opens; requests past it wait for one. At least `1`. |
| `KURRA_DB_MAX_IDLE_CONNS` | `64` | Most idle connections it keeps open for reuse, capped at the open limit. At least `1`. |
| `KURRA_DB_CONN_MAX_IDLE_TIME` | `5m` | How long an idle connection is kept before it is closed. Greater than zero. |

kurra warns at start when its pools together can open more connections than
the database accepts.

**TLS to the database.** To verify a managed database's certificate, use
`sslmode=verify-full` in `KURRA_DATABASE_URL`. Its CA is usually not in the
system trust store, so name it with `sslrootcert=<path>`. For Amazon RDS,
that's the bundle at
`https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem`. Without
it, connecting fails with `certificate verify failed`.

**Sizing for the first advisory sync.** On first start kurra imports OSV
advisory data: about 1.3 GB downloaded and several GB written, over an hour or
more. It logs a warning when the import starts, and how many ecosystems remain
as each one finishes. A small or burstable database (an RDS `db.t4g.micro`,
say) runs out of CPU credits during it, and every request slows to seconds
until it ends. Give the database 2 vCPU and 4 GB or more, or lower
`advisories.osv.workers` (`KURRA_OSV_WORKERS`, default `4`) to `1` to spread
the load over a longer import. You can also leave the sync off
(`advisories.osv.sync_enabled: false`) for a trial.

## Storage

kurra starts without any object storage configured, and the server reads
no storage settings from the environment. Every tenant configures its own
bucket before its registries can serve files: until then every file
download and publish for that tenant fails with HTTP 424 (metadata proxied
live, such as an npm package document, still answers). Configure it from the
console's Object storage screen, or with
`PUT /api/v1/tenants/{id}/bucket` followed by
`POST /api/v1/tenants/{id}/bucket/test-connection`. For the bundled
rustfs, use its Service address as the endpoint (kurra's address for it
inside the cluster), the credentials and bucket the chart's `rustfs.*`
values set, and force-path-style on. kurra refuses a bucket endpoint that
resolves to a private address, and a Service name resolves to one: either an
organization owner approves it on the bucket (`allow_private_endpoint`),
or, on a
single-organization install you control, set
`KURRA_ALLOW_PRIVATE_UPSTREAMS=true`, which lets every tenant-configured
address be private. Add a `public_endpoint` (an https address clients can
reach) only if a registry should send clients to storage directly. One
bucket belongs to one tenant, and a tenant with stored content can't be
switched to a different bucket. See [docs/storage.md](../docs/storage.md)
for both backends, a Kubernetes example and troubleshooting.

A write that is killed midway (a pod killed during a cold fetch or a
publish) can leave an incomplete multipart upload in the bucket: never
readable, but its parts are stored and billed. Every 6 hours kurra aborts
the ones under its own prefixes (the tenant's and each registry's) that
were started more than a day ago; the credentials or role need
`s3:ListBucketMultipartUploads` on the bucket and `s3:AbortMultipartUpload`
on its objects for that. kurra never writes the bucket's lifecycle
configuration, so also add an `AbortIncompleteMultipartUpload` rule of 1
day to the bucket where the backend supports lifecycle rules. It covers
what kurra cannot see, such as uploads under a deleted registry's prefix.
On AWS S3:

```sh
aws s3api put-bucket-lifecycle-configuration --bucket BUCKET \
  --lifecycle-configuration '{"Rules":[{"ID":"abort-incomplete-uploads","Status":"Enabled","Filter":{},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":1}}]}'
```

This replaces any lifecycle configuration the bucket already has: add the
rule to the existing ones instead if there are any
(`aws s3api get-bucket-lifecycle-configuration --bucket BUCKET`).

Delivery mode is a per-registry setting and defaults to `proxy`: bytes
stream through kurra. Nothing is redirected unless a registry is set to
`redirect`, and then only large artifact files of ecosystems whose clients
handle it (a 307 to a short-lived presigned URL). See
[docs/delivery-mode.md](../docs/delivery-mode.md).

| Variable | Default | What it does |
|---|---|---|
| `KURRA_PRESIGN_TTL` | `15m` | How long a presigned URL stays valid; greater than zero, at most `168h`. |
| `KURRA_REDIRECT_MIN_BYTES` | `1048576` | Smallest artifact a registry in redirect mode sends to storage. |
| `KURRA_ALLOW_HTTP_PUBLIC_ENDPOINT` | `false` | Allow a plain-http bucket public endpoint (dev and test only). |
| `KURRA_SHUTDOWN_ACCEPT_GRACE` | `5s` | How long after a stop signal kurra keeps accepting and serving, with `/readyz` already failing and every connection closed after its response, so a load balancer can drop it before it refuses anything; `0` turns it off. It comes before `KURRA_SHUTDOWN_TIMEOUT` and `KURRA_SHUTDOWN_DRAIN_TIMEOUT`, not out of them. |
| `KURRA_SHUTDOWN_TIMEOUT` | `25s` | Time a stop signal gives running background jobs and the final writes after the accept grace, the last 5s kept for the final writes and closing the database; at least `10s`. The metrics and River UI listeners drain within this less 5s. |
| `KURRA_SHUTDOWN_DRAIN_TIMEOUT` | `5m` | Time a stop signal gives requests in flight, downloads above all, after the accept grace before their connections are reset (see [delivery mode](../docs/delivery-mode.md#rotating-pods-during-a-download)); new connections are refused meanwhile, and the final writes still get 5s after it. kurra exits as soon as nothing is left, so an idle instance stops in seconds. `0` gives requests `KURRA_SHUTDOWN_TIMEOUT` less 5s instead. Keep the orchestrator's grace period at least the accept grace plus the longer of `KURRA_SHUTDOWN_TIMEOUT` and this plus 5s, plus 8s (plus any preStop delay): 318s with the defaults. |
| `KURRA_USAGE_FLUSH_INTERVAL` | `5s` | How often each instance writes the usage it metered to the database, in one statement; greater than zero, at most `1m`. Usage another instance metered shows within this long; an instance that crashes loses at most this much. |
| `KURRA_METADATA_FRESHNESS` | `60s` | How long a live metadata document (a package document, an index) is served from memory without asking the upstream; an upstream `Cache-Control` can only shorten it. `0` asks the upstream on every request. See [live metadata](../docs/gateway/flows.md#package-documents-live-metadata). |
| `KURRA_METADATA_STALE_WHILE_REVALIDATE` | `60s` | How much longer an older copy is still served while one background request revalidates it; never longer than the copy's own lifetime. `0` makes those requests wait for the upstream. |
| `KURRA_MEMORY_LIMIT_RATIO` | `0.85` | Share of the container's memory limit (cgroup v2 `memory.max` or v1 `memory.limit_in_bytes`) set at start as the Go runtime's soft memory limit, so the garbage collector keeps the heap under the limit instead of the container being OOM-killed. From `0` (off) to `1`. Nothing is set without a container limit, and an explicit `GOMEMLIMIT` always wins. |
| `KURRA_HTTP_IDLE_TIMEOUT` | `120s` | How long every listener keeps an idle keep-alive connection open. Keep it above the upstream keep-alive timeout of the proxy in front of kurra (nginx and AWS ALB 60s, Traefik 90s): a proxy that reuses a connection kurra has just closed answers that request 502. |
| `KURRA_STORAGE_READ_IDLE_TIMEOUT` | `30s` | How long a read of a stored object (a cache hit, a hosted file) may wait for the bucket to send more of it before the read fails and the client's download is cut off; greater than zero. A bucket that slows down is waited for; one that stops sending is not. |
| `KURRA_STORAGE_WRITE_STALL_TIMEOUT` | `2m` | How long a write of a fetched file to the bucket may go without taking more bytes, or without finishing once it has them all, before it is abandoned; greater than zero. It applies to each part uploaded while the file is fetched and to the commit after its checks. The fetch fails (`503` with `Retry-After`, and is retried by the next request) instead of holding every request waiting for that file. Time spent waiting on the upstream or a slow client does not count. |
| `KURRA_SPOOL_DIR` | the system temp directory | Absolute path of the local directory a cold file is written to once as it arrives: its checks read it there, its parts are uploaded from it, and the requests waiting on it are served from it once it is committed. Created at start if missing. Give it its own disk-backed volume (the Helm chart mounts an `emptyDir` at `/var/spool/kurra`), not tmpfs, whose pages count against the memory limit. |
| `KURRA_SPOOL_BUDGET_BYTES` | `4294967296` (4 GiB) | What the files being fetched and checked may hold between them, in bytes, counting the capacity of their memory buffers and what is on disk; greater than zero, and with `KURRA_SPOOL_SERVE_BUDGET_BYTES` below the size of the volume. A fill waits up to `KURRA_SPOOL_WAIT` for room; after that, a file whose checks read its bytes (a content verifier, a package's own metadata, a build attestation) is answered `503` with `Retry-After`, and one held only to its digest goes to the bucket from a few parts in memory instead (at most `KURRA_FILL_DIRECT_MAX` such fetches per replica). A file whose client checks its digest is streamed to its clients while it arrives only when it is admitted here whole (see [the digest-pinned tail](../docs/gateway/flows.md#the-digest-pinned-tail)): to stream files up to L while the other fills hold up to U, set it to at least 4/3 × (L + U). For example, 2 GiB layers beside 1 GiB of other fills need 4 GiB, the default; 4 GiB layers beside 2 GiB need 8 GiB, and a spool volume to match. Any other client gets no byte until the whole file is stored, so the largest cold file it waits for is about its timeout times the upstream's rate (see the [client-timeout envelope](../docs/gateway/flows.md#client-timeout-envelope)). |
| `KURRA_SPOOL_SERVE_BUDGET_BYTES` | `1073741824` (1 GiB) | What committed files may hold in `KURRA_SPOOL_DIR` while the clients that waited on them read them; greater than zero. A file with no room is read from the bucket instead, and a client that has read for 30s, or reads while this is past four fifths full, reads the rest from the bucket. |
| `KURRA_SPOOL_WAIT` | `5s` | How long a fill waits for room in `KURRA_SPOOL_BUDGET_BYTES`, when it starts and while it runs; `0` does not wait. A running fill gets room ahead of a new one. |
| `KURRA_SPOOL_MAX_FILE_BYTES` | `1073741824` (1 GiB) | The largest file spooled whole; greater than zero. A larger one is stored without a local copy, so it is not checked on its bytes. A file whose client checks its digest is not held to it, only to what `KURRA_SPOOL_BUDGET_BYTES` admits. |
| `KURRA_FILL_DIRECT_MAX` | from the memory limit | Most fills on this replica at once that send their file to the bucket from memory, three parts each (storage-direct fills: still checked before they commit, and unrelated to the retired `direct` fetch mode). Unset or `0`, as many as take an eighth of the Go memory limit, at least `2`, or `16` with no limit: `3` for a 512 MiB container. |
| `KURRA_FILL_PART_WORKERS` | `4` | Parts one fill uploads at once; greater than zero. |
| `KURRA_STORAGE_PART_SIZE_BYTES` | `0` (5 MiB) | Part size of a fill's upload; anything under S3's 5 MiB minimum is that minimum. Larger parts mean fewer requests and more memory per storage-direct fill. |
| `KURRA_FILL_MAX_CHECKING` | `0` (four per CPU, at least 16) | Most fills on this replica checking and committing their file at once, once it has arrived; the rest wait their turn with their bytes held. |
| `KURRA_HTTP_MAX_HEADER_BYTES` | `131072` | Largest request line plus headers one request may carry, in bytes, at least `4096`; a larger request is answered 431. The default is twice what common front proxies pass on (Envoy 60 KiB, AWS ALB 64 KB). |
| `KURRA_HTTP_WRITE_IDLE_TIMEOUT` | `90s` | How long one write of a streamed artifact may wait on a client that has stopped reading before kurra cuts the connection; greater than zero. It bounds each write, not the download, so a slow client that keeps reading is never cut. Keep it above the upstream (60s) and storage (`KURRA_STORAGE_READ_IDLE_TIMEOUT`, 30s) stall limits, so a stalled source is reported as itself rather than as the client. A stalled client otherwise holds a request, a storage read and a slot of its tenant's concurrency limit until the connection dies. |
| `KURRA_HTTP_BODY_IDLE_TIMEOUT` | `60s` | How long a request body (an upload, a publish, an OCI blob chunk) may go without sending a byte before kurra fails the read, answers 408 Request Timeout and closes the connection; greater than zero. It bounds a stall, not the whole upload: an upload of any size takes as long as it needs while bytes keep arriving. Small JSON and form bodies also keep their own 30s limit for the whole body. kurra sets no overall read timeout, so leave the ingress's own read timeout for uploads unset or long (Traefik's `respondingTimeouts.readTimeout` cuts any upload that takes longer as a whole). |
| `KURRA_HTTP_BODY_MIN_RATE` | `0` | Slowest a request body may arrive, in bytes per second, measured over windows of `KURRA_HTTP_BODY_IDLE_TIMEOUT` spent waiting for it, so time kurra itself spends between reads never counts against the client; `0` sets no floor. It ends a body that sends just enough to beat the idle timeout. |

### Upstream load

What protects an upstream registry is how many calls kurra has open to it at
once. A call holds its slot from the request until its response body has been
read to the end or closed, so a multi-minute layer download holds one for
minutes. Artifact fetches and metadata reads (package documents, indexes,
probes) have separate slots, so long downloads never hold up a revalidation;
an upstream sees at most twice the host cap from one replica. The caps are
counted per replica, also when Valkey is configured, so N replicas open up to
N times the host cap toward one upstream. Without a shared replica count
(always in the open-source edition) a `cluster_max_inflight` is per replica
too: to hold a host to a cluster figure there, set its `max_inflight` to that
figure divided by the replica count. Each open artifact fill also holds
replica memory, about 512 KiB, or three parts for one sent to the bucket from
memory, so a third cap, derived from the replica's memory limit, bounds the
fills open on it across every host.

The slots are handed out by fair queuing: each free slot goes to the tenant
holding the fewest, then to its user or token and its mirror holding the
fewest, so tenants share a host and the replica equally however long their
downloads run. While the deployment has two or more tenants, one tenant holds
at most half of a host and half of the replica, and an eighth of each is kept
for tenants holding nothing there, so a quiet tenant's first request starts at
once. A host that answers `429` or `503` is paused for that caller (its
credential, or the anonymous egress) with everything queued for it; one that
keeps failing is cut off by a breaker for 30 s at a time, with one probe let
through; and its cap halves on `503`s and header timeouts, doubling back every
10 s towards the cap that last held, then growing a slot every 10 s. A call refused, or one that waits out the queue wait, is answered
`503` with a `Retry-After` of the queue wait or its tenant's measured turn,
spread so clients refused together come back apart, or a cached package
document is served stale. With more than one replica, route each path to one
pod (the Helm chart's `ingress.hashRouting`; see
[Routing and affinity](#routing-and-affinity)), so a cold file is fetched once
rather than by every pod its clients reach. The rate limit is a politeness
ceiling on top, for calls too short for the caps to bound; with Valkey its
buckets are shared, so it is the cluster-wide politeness control. A mirror
with its own upstream credential has its own rate budget.

| Variable | Default | What it does |
|---|---|---|
| `KURRA_UPSTREAM_MAX_INFLIGHT_PER_HOST` | `64` | Most calls open at once toward one upstream host, all tenants together, per kind; `0` turns the cap off. |
| `KURRA_UPSTREAM_HOST_LIMITS` | none | Per-host overrides, as a JSON object of hosts to limits, such as `{"ghcr.io": {"max_inflight": 16, "rps": 50, "burst": 100}}`: `max_inflight` replaces the per-host cap, `cluster_max_inflight` is a cap across the deployment divided between the live replicas instead, and `rps` with `burst` replace the shared rate ceiling toward the host, from every tenant together. Hosts are matched however they are spelled (case, `:443`, a trailing dot, `registry-1.docker.io` for `docker.io`). |
| `KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL` | from the memory limit | Most artifact calls open at once on this replica, every host and tenant together; metadata reads are not counted. Unset, it is the `KURRA_FILL_DIRECT_MAX` storage-direct fills plus as many 512 KiB spooled fills as fit in what they leave of half the Go memory limit (see `KURRA_MEMORY_LIMIT_RATIO`), from `16` to `1024`, or `64` with no limit: `348` for a 512 MiB container, `667` for a 1 GiB one. The value in effect is logged at start. `0` turns the cap off. With two or more tenants, one tenant takes at most half of it. |
| `KURRA_UPSTREAM_QUEUE_WAIT` | `5s` | How long a call waits for a free slot before it is refused; `0` refuses at once when none is free. |
| `KURRA_UPSTREAM_FAIR_QUEUING` | `true` | A kill switch: `false` makes each cap a first-come line, with no pause, breaker or adaptive cap in the queue. The backoff window before a call stays. It also removes tenant isolation entirely: with no half-a-host ceiling, one busy tenant can hold every slot of a host and of the replica. |
| `KURRA_UPSTREAM_MAX_INFLIGHT_PER_TENANT`, `KURRA_UPSTREAM_QUEUE_PER_SLOT` | removed | No longer read; fair queuing's half-a-host ceiling and its queue bounds replace them. A warning is logged at start while either is set. |
| `KURRA_UPSTREAM_RATE_LIMIT` / `KURRA_UPSTREAM_RATE_BURST` | `200` / `400` | Artifact fetches a tenant may start per second toward one upstream, and the burst; all tenants together get four times that. `0` turns it off. |
| `KURRA_UPSTREAM_METADATA_RATE_LIMIT` / `KURRA_UPSTREAM_METADATA_RATE_BURST` | `200` / `400` | The same for metadata reads. |

## OSV advisory data

kurra keeps a local copy of the [OSV](https://osv.dev) advisory database,
which feeds the security advisories list and each package's vulnerability
status. The sync is on by default in every edition:

| Variable | Default | What it does |
|---|---|---|
| `KURRA_OSV_SYNC_ENABLED` | `true` | Sync OSV advisories for every supported ecosystem. Set `false` for an air-gapped install or one that must not reach the public OSV bucket; syncing then stops and the advisory views report packages as not checked. |

The first start downloads about 1.26 GB compressed across the fifteen
supported ecosystems (Ubuntu is the largest at 792 MB, then npm at 219 MB)
and writes several GB to Postgres. Later runs fetch only what changed,
hourly. Each archive is spooled to the container's temp directory, so that
directory must fit at least the largest archive, and up to four are spooled
at once; with a read-only root filesystem, mount a volume of several GB at
`/tmp`. Set `KURRA_OSV_SYNC_ENABLED=false` (`advisories.osv.sync_enabled` in
the config file) to turn it off.

**Enterprise only: container image contents.** The enterprise build checks
the packages each cached image's SBOM lists against these advisories. Many
images are built from Wolfi, Chainguard or Bitnami packages, which no kurra
ecosystem syncs, so the enterprise build syncs those three OSV families as
well:

| Variable | Default | What it does |
|---|---|---|
| `KURRA_OSV_IMAGE_FAMILIES` | all three | The extra OSV families synced for image contents: a comma-separated subset of `Wolfi`, `Chainguard` and `Bitnami`, or `none`. An unknown name fails startup. An image's packages from a family that is not synced are listed as not evaluated. |

The three add about 1.5 GB compressed to the first download and about 6 GB
to the database (Chainguard about 4.3 GB, Wolfi about 1.6 GB). Chainguard's
archive, about 1.2 GB, then becomes the largest one spooled to the temp
directory. With the Helm chart, set `configFile.advisories.osv.image_families`. Whether findings
are only reported or also refuse later pulls of an image is the
`advisory_image_mode` setting (Policies in the console).

## EPSS exploit scores

kurra keeps a local copy of the [FIRST.org EPSS](https://www.first.org/epss/)
scores, the modelled probability that a CVE is exploited in the next 30 days,
and shows them next to advisories. The sync is on by default in every edition:

| Variable | Default | What it does |
|---|---|---|
| `KURRA_EPSS_ENABLED` | `true` | Sync the EPSS scores. Set `false` for an air-gapped install or one that must not reach `epss.empiricalsecurity.com`; no job runs, and advisories carry no exploit score. |

The feed is one file of about 3 MB, published daily. The job checks every
six hours but downloads only when a newer day is available, so expect one
download a day to `https://epss.empiricalsecurity.com` (HTTPS, subject to the
same proxy and private-address rules as every other outbound fetch). The first
sync, and each daily one, writes about 395,000 rows in one transaction
(roughly 100 to 150 MB of WAL).

The sync appears in the Jobs admin as `epss.sync`. To force a reload of the
same day's file (for example after restoring an empty table, or to accept a
feed that is legitimately much smaller than the last one), run:

```sql
UPDATE epss_sync_state SET score_date = NULL, row_count = 0;
```

and then use "run now" on `epss.sync`. Advisories lacking a CVE id, or whose
CVE the feed does not score, simply show no score. Scores for npm advisories
come through the synced OSV data (GHSA ids map to CVE ids there), so leaving
`KURRA_OSV_SYNC_ENABLED=false` leaves most npm advisories without one.

## Known exploited vulnerabilities (CISA KEV)

kurra keeps a local copy of CISA's
[Known Exploited Vulnerabilities](https://www.cisa.gov/known-exploited-vulnerabilities-catalog)
catalogue, the CVEs CISA has seen exploited in the wild, and shows an advisory's
entry next to it. The data is released under CC0 1.0. The sync is on by default
in every edition:

| Variable | Default | What it does |
|---|---|---|
| `KURRA_KEV_ENABLED` | `true` | Sync the KEV catalogue. Set `false` for an air-gapped install or one that must not reach `www.cisa.gov`; no job runs and no new entry arrives. Entries already loaded keep showing, with a notice after three days without a successful sync. |

The catalogue is one JSON file of about 200 KB compressed (under 2 MB
decoded). The job runs every four hours and applies the whole catalogue each
time, so expect one small download to `https://www.cisa.gov` (HTTPS, subject to
the same proxy and private-address rules as every other outbound fetch, and
refused if it redirects). The request carries kurra's user agent and your
egress address, as every upstream fetch does. A catalogue that is empty, that
has more entries failing validation than a handful, or that would remove more
than the larger of 25 entries and 5% of those stored is refused: nothing is
applied and the job is cancelled, not retried. An older catalogue than the one
applied is ignored.

The sync appears in the Jobs admin as `kev.sync`. Every run applies the whole
catalogue, so a truncated or restored-empty `kev_entries` is refilled by the next
run (or "run now" where the Jobs admin offers it); no state needs resetting. If a
legitimately large removal is refused, delete the stale rows or truncate the
table and run it again:

```sql
TRUNCATE kev_entries;
```

An advisory is matched by CVE id, so an advisory with no CVE id cannot be matched
and shows nothing; that is not the same as "not on the list". Entries for npm
advisories come through the synced OSV data (GHSA ids map to CVE ids there), so
leaving `KURRA_OSV_SYNC_ENABLED=false` leaves most npm advisories unmatched.
Prometheus: `kurra_kev_sync_seconds_since_success` and
`kurra_kev_sync_runs_total{result}` (`applied`, `noop`, `failed`, `rejected`).
Useful alerts: the gauge above 86400, an absent gauge on a day-old process, and
any `rejected` run.

## Homebrew formula metadata

kurra serves Homebrew's signed formula metadata at `/homebrew/api/`, for brew's
`HOMEBREW_API_DOMAIN`, without authentication (see `docs/homebrew/README.md`):

| Variable | Default | What it does |
|---|---|---|
| `KURRA_HOMEBREW_METADATA_ENABLED` | `true` | Serve the route. Off, it is a 404 and brew reads formulae.brew.sh itself. |
| `KURRA_HOMEBREW_METADATA_DIR` | the temp directory | Where each replica keeps its copies, in a `kurra-homebrew-metadata-*` directory of its own; nothing else there is touched, and such directories untouched for a day are removed. The chart mounts a disk-backed emptyDir (`homebrewMetadata`). |
| `KURRA_HOMEBREW_METADATA_BUDGET_BYTES` | `1073741824` | The disk those copies may take, gzip copies included; every platform's current files take about 300 MB. |
| `KURRA_HOMEBREW_METADATA_RATE`, `_BURST` | `5`, `50` | Requests per second per client address (an IPv6 /64). Set `KURRA_TRUSTED_PROXIES` behind an ingress, or every client shares its address. |

Each replica fetches a file from formulae.brew.sh when a client asks for it and
it holds none fresher than a minute, through the same rate limits, backoff and
private-address rules as every other upstream fetch. The route writes nothing
to the database.

A homebrew registry finds out which formula a bottle digest belongs to from a
deployment-wide map, seeded from Homebrew's signed formula metadata. The job
(`homebrew.seed` in the Jobs admin) looks every 5 minutes, and fetches nothing
until some tenant has a homebrew registry, and then once an hour: a new
deployment's first homebrew registry is seeded within 5 minutes. Each fetch is a
conditional request for
`https://formulae.brew.sh/api/formula.jws.json` (about 5 MB compressed, 35 MB
decoded), through the same rate limits, backoff and private-address rules as
every other upstream fetch, refused if it redirects. Usually the answer is a
304. The file is verified against the public key brew ships before anything is
applied; one that fails verification, lists no bottles, or is over 128 MB is
refused and the job is cancelled, not retried. Rows are only ever added, so an
older file applies nothing.

Prometheus: `kurra_homebrew_seed_runs_total{result}` (`applied`,
`not_modified`, `unchanged`, `idle`, `failed`, `rejected`),
`kurra_homebrew_seed_seconds_since_verified` (reported only while a homebrew
registry exists) and `kurra_homebrew_bottle_conflicts`. Useful alerts: the
gauge above 86400, any `rejected` run, and conflicts above 0. A conflict is a
bottle digest seen with two formula identities; pulls of it are refused, and
the `homebrew: bottle digest seen with a second identity` error log names it.
It should never happen.

A bottle index a registry has been served is kept, and answered again
whenever ghcr.io cannot confirm it: current brew stops an install when an index
request fails. `kurra_homebrew_index_stored_copy_age_seconds` is a histogram of
how long since ghcr.io last confirmed each index served that way. Alert when
any falls above 604800 (7 days), for example
`increase(kurra_homebrew_index_stored_copy_age_seconds_count[1h]) - increase(kurra_homebrew_index_stored_copy_age_seconds_bucket{le="604800"}[1h]) > 0`:
a long ghcr.io outage, or a credential ghcr.io refuses. A refused credential
also shows as `credential_rejected` in the registry's upstream health.

## TLS

No TLS-terminating reverse proxy is bundled here (no Caddy, no nginx). If
you already run an ingress or load balancer in front of your Docker
hosts, put this stack behind it and terminate TLS there — that's the
expected setup for most self-hosted deployments.

If you have no fronting proxy at all, kurra can terminate TLS itself:
set `KURRA_TLS_CERT_FILE`/`KURRA_TLS_KEY_FILE` (the chart's `tls.*`
values). Some TLS is not optional if you want browser
sign-in to work at all: the session cookie is always Secure, so
cookie-based sign-in silently doesn't work over plain HTTP, whether that
HTTPS terminates at your own ingress or at kurra itself.

## Hostname-addressed registries

Docker, Helm OCI and Terraform registries are served at
`<slug>.<base domain>` by a second listener, off by default. To enable it:

- Set `registryListener.enabled` and `registryListener.baseDomain` in the
  chart (`KURRA_REGISTRY_BASE_DOMAIN`).
- Point wildcard DNS (`*.<base domain>`) at the ingress or load balancer.
- Provide a certificate covering `*.<base domain>`, at the ingress
  (`registryListener.ingress.tls`) or in kurra
  (`KURRA_REGISTRY_TLS_CERT_FILE`/`KURRA_REGISTRY_TLS_KEY_FILE`). Docker
  clients require TLS for any host that is not `localhost`.

### Choosing a registry's hostname

A registry is always reachable at `<slug>.<base domain>`, its platform
hostname, which never goes away. A tenant can also give it a hostname of its
own with `hostname` when it creates the registry, or by changing it later
(`PATCH` with `hostname` and `confirm_hostname_change`). The chosen hostname
becomes the registry's primary; the platform hostname and any replaced one
keep serving, so lockfiles that recorded them still work. A hostname stops
serving only when it is released
(`DELETE /api/v1/tenants/{tenant_id}/registry-hostnames/{hostname}`).

- A name under the base domain (`acme.<base domain>`) needs nothing more: the
  wildcard DNS and certificate already cover it.
- Any other name (`docker.example.com`) must already resolve to the registry
  listener and have a certificate in place. Kurra neither creates the DNS
  record nor obtains the certificate. `KURRA_REGISTRY_HOSTNAME_VERIFY` says
  how such a name is proven to belong to the tenant claiming it:
  - `cname` (the default): the name must have two records, checked when it is
    claimed. A CNAME to the registry's platform hostname (`docker.example.com
    CNAME <slug>.<base domain>`) shows where it points, and a TXT record with
    the tenant's own value (`_kurra-challenge.docker.example.com TXT
    kurra-verify=<token>`) shows which tenant is claiming it. The console
    shows both, and `GET
    /api/v1/tenants/{tenant_id}/registry-hostnames/challenge` returns the TXT
    value, which is the same for every hostname of the tenant and never
    changes. Apex names cannot be CNAMEs and are refused. A refusal says which
    records to add. A tenant can verify once every 2 seconds.
  - `off`: any valid name is accepted without a lookup, for a deployment whose
    operator manages DNS themselves. Do not use it where tenants are not
    trusted: one tenant could claim a name another tenant's DNS already
    points at the shared listener.

  With `cname`, Kurra rechecks the CNAME of every verified name every
  `KURRA_REGISTRY_HOSTNAME_RECHECK_INTERVAL` (default 6h). The TXT record is
  only needed to claim a name, and names claimed before it was asked for stay
  valid. A name whose CNAME
  stops pointing at its registry is flagged on the registry (a warning, and
  `verify_failing_since` on the hostname) and in the audit log. If it is still
  failing after `KURRA_REGISTRY_HOSTNAME_RECHECK_GRACE` (default 168h, 7 days)
  it is released, as if the tenant had released it: it stops serving, the
  registry falls back to its platform hostname if it was the primary, and
  anyone who can prove it may claim it. A passing check clears the failure.
- An unlicensed deployment allows 3 custom hostnames per registry (the
  primary and replaced ones that still serve; the platform hostname is free).
  A license can raise that.

## Routing and affinity

With more than one replica, the proxy in front of kurra should send every
request for one file to one pod. A cold file is then fetched from the upstream
once, and every client waiting for it is served from that pod. Without it, a
file pulled through N pods is fetched up to N times. Without a license, this
routing is the only thing that keeps a cold file to one upstream fetch across
replicas. With a license, the fetch lease does that across pods without help
from the proxy, and hash routing only raises each pod's local hit rate.

The proxy must pick the pod itself. One that forwards to the Service's cluster
IP lets kube-proxy spread the connections again. Every controller below sends
to pod endpoints by default.

### The Helm chart

`ingress.hashRouting` (default `true`) adds
`nginx.ingress.kubernetes.io/upstream-hash-by: "$request_uri"` to the chart's
Ingress, and to the registry listener's Ingress when that is enabled. An
annotation of the same name in `ingress.annotations` or
`registryListener.ingress.annotations` wins. Only ingress-nginx reads it; other
controllers ignore it and need their own setting from the table below.

### The hash key

Hash on host plus path, without the query string: `$host$uri` in nginx. The
chart's default, `$request_uri`, is path plus query, with no host. To key on
the host as well, set the annotation on both Ingresses:

```yaml
ingress:
  annotations:
    nginx.ingress.kubernetes.io/upstream-hash-by: "$host$uri"
registryListener:
  ingress:
    annotations:
      nginx.ingress.kubernetes.io/upstream-hash-by: "$host$uri"
```

- **Why the host:** the registry listener and custom hostnames serve the same
  paths for different registries (`/v2/library/node/manifests/22` on every
  Docker mirror). On the path alone each file still reaches one pod, but every
  registry's copy of a popular path lands on the same pod. A registry reached
  under two hostnames is hashed to up to two pods, one per name.
- **Why not the query:** no ecosystem keys a cached artifact by its query
  string. Queries carry listing and search parameters (OCI tag pages and
  referrers, NuGet search), and including them only moves requests between
  pods.

Where a proxy hashes only one value, use the path.

### ingress-nginx

ingress-nginx was retired in March 2026, with no further releases or security
fixes ([Kubernetes blog, 2025-11-11](https://kubernetes.io/blog/2025/11/11/ingress-nginx-retirement/);
[statement from the Steering and Security Response Committees, 2026-01-29](https://kubernetes.io/blog/2026/01/29/ingress-nginx-statement/)).
Existing deployments keep working, and the chart's annotation keeps working
wherever the controller is still run. Elsewhere, use your controller's own
setting.

### By implementation

| Implementation | Path hashing | Bounded load | Timeout to set |
|---|---|---|---|
| [ingress-nginx](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/annotations/#custom-nginx-upstream-hashing) (retired) | `upstream-hash-by: "$host$uri"` | no | [`proxy-read-timeout`](https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/annotations/#custom-timeouts) (60 s by default) |
| [NGINX Gateway Fabric](https://docs.nginx.com/nginx-gateway-fabric/traffic-management/upstream-settings/) | `UpstreamSettingsPolicy` with `loadBalancingMethod: "hash consistent"` and `hashMethodKey: "$uri"`; one variable only, so no host | no | [`ProxySettingsPolicy`](https://docs.nginx.com/nginx-gateway-fabric/traffic-management/proxy-settings/) `timeout.read` (2.6 and later; nginx's default is 60 s). HTTPRoute `timeouts` are [not supported](https://docs.nginx.com/nginx-gateway-fabric/overview/gateway-api-compatibility/). |
| [Kong](https://developer.konghq.com/kubernetes-ingress-controller/load-balancing/) | `KongUpstreamPolicy` with `algorithm: consistent-hashing` and [`hashOn.input: path`](https://developer.konghq.com/kubernetes-ingress-controller/reference/custom-resources/#kongupstreamhash): the path, without host or query | no | [`konghq.com/read-timeout`](https://developer.konghq.com/kubernetes-ingress-controller/reference/annotations/#konghq-com-read-timeout) on the Service, in milliseconds (60000 by default) |
| [Envoy Gateway](https://gateway.envoyproxy.io/docs/tasks/traffic/load-balancing/) | `BackendTrafficPolicy` `loadBalancer.consistentHash` with [`type: Headers`](https://gateway.envoyproxy.io/docs/api/extension_types/#consistenthash) on `:authority` and `:path`: unverified¹ | no | HTTPRoute [`timeouts.request` and `timeouts.backendRequest`](https://gateway.envoyproxy.io/docs/tasks/traffic/http-timeouts/) (15 s by default) |
| [Istio](https://istio.io/latest/docs/reference/config/networking/destination-rule/#LoadBalancerSettings-ConsistentHashLB) | `DestinationRule` `consistentHash.httpHeaderName: ":path"`: unverified¹; one header only, so no host | no | none: a route has [no timeout by default](https://istio.io/latest/docs/reference/config/networking/virtual-service/#HTTPRoute-timeout) |
| [Traefik](https://doc.traefik.io/traefik/reference/routing-configuration/http/load-balancing/service/) | client IP only (`strategy: hrw`), which keeps a client on one pod, not a file | no | none for downloads ([`responseHeaderTimeout`](https://doc.traefik.io/traefik/reference/routing-configuration/http/load-balancing/serverstransport/) is 0 s by default); the entry point's [`respondingTimeouts.readTimeout`](https://doc.traefik.io/traefik/reference/install-configuration/entrypoints/) (60 s by default) bounds a whole upload |
| [Cilium](https://docs.cilium.io/en/stable/network/servicemesh/ingress-to-gateway/nginx-annotations-migration/) | none: `upstream-hash-by` is not yet supported, and its Envoy clusters are round robin | no | HTTPRoute `timeouts.request` and `timeouts.backendRequest`, or the Ingress annotation [`ingress.cilium.io/request-timeout`](https://docs.cilium.io/en/stable/network/servicemesh/ingress/); set it explicitly² |
| [HAProxy](https://docs.haproxy.org/3.2/configuration.html#4.2-balance) | `balance uri path-only`, or `balance hash base` for host plus path, with [`hash-type consistent`](https://docs.haproxy.org/3.2/configuration.html#4.2-hash-type) | [`hash-balance-factor`](https://docs.haproxy.org/3.2/configuration.html#4.2-hash-balance-factor) | [`timeout server`](https://docs.haproxy.org/3.2/configuration.html#4.2-timeout%20server) and `timeout client` |
| Raw Envoy | a `RING_HASH` or `MAGLEV` cluster, with [`hash_policy` headers](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-msg-config-route-v3-routeaction-hashpolicy-header) `:authority` and `:path` (a `regex_rewrite` strips the query) | [`hash_balance_factor`](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#envoy-v3-api-field-config-cluster-v3-cluster-commonlbconfig-consistenthashinglbconfig-hash-balance-factor) | the route's [`timeout`](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-timeout) (15 s by default, `0s` turns it off) and [`idle_timeout`](https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-idle-timeout) (the [stream idle timeout](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto#envoy-v3-api-field-extensions-filters-network-http-connection-manager-v3-httpconnectionmanager-stream-idle-timeout) is 5 min by default) |

¹ Both pass the header name unchanged to Envoy's header hash policy, but
neither documents hashing on a pseudo-header such as `:path`; test it before
relying on it. `:path` includes the query string, and neither exposes Envoy's
`regex_rewrite` to strip it.

² Cilium's docs give an Ingress no limit by default, but a route with no
timeout set is generated without one, which Envoy reads as 15 s. This is
unverified on a running cluster, so set the timeout.

### Timeouts

Every route in front of kurra needs a timeout longer than a cold fill. A
request that cannot tail its fill gets no byte until the whole file has been
fetched, checked and stored; the
[client-timeout envelope](../docs/gateway/flows.md#client-timeout-envelope)
gives the largest file a client waits for. A proxy has one of two kinds of
timeout:

- **A read timeout** (nginx's `proxy-read-timeout`, NGINX Gateway Fabric's
  `timeout.read`, Kong's `read-timeout`, HAProxy's `timeout server`) bounds the
  gap between two reads, so it bounds only that silent wait. Set it above the
  slowest cold fetch of a large file you expect; the Helm chart's
  [ingress guidance](helm/kurra/README.md#ingress-buffering-and-timeouts) uses
  600 s.
- **A request timeout** (Envoy's route `timeout`, Gateway API's
  `timeouts.request` and `timeouts.backendRequest`) bounds the whole response,
  so it also bounds a long download at the client's pace, tailed or not. Envoy
  Gateway's default of 15 s turns every cold fill over 15 s into a `504`. Set
  both to `0s` (no limit) on kurra's routes, or above the longest whole
  download. kurra bounds a stalled client or upload itself
  (`KURRA_HTTP_WRITE_IDLE_TIMEOUT`, `KURRA_HTTP_BODY_IDLE_TIMEOUT`).

```yaml
# an HTTPRoute rule
rules:
  - backendRefs:
      - name: kurra
        port: 80
    timeouts:
      request: 0s
      backendRequest: 0s
```

### Bounded load

A load bound (HAProxy's `hash-balance-factor`, Envoy's `hash_balance_factor`)
caps each pod at a percentage of the average load and sends the overflow to
another pod. The clients waiting on one cold file are such a load, so the
overflow of one hot object reaches a second pod, which starts its own fill of
the same object: a second upstream fetch. Without a license, use a high factor
(150 to 200) or none. With a license, the second pod waits on the first pod's
fetch through the fetch lease, so a bound costs no extra upstream fetch.

### HAProxy example

HAProxy picks pods by resolving a headless Service, so add one beside the
chart's (match the selector to your release):

```yaml
apiVersion: v1
kind: Service
metadata:
  name: kurra-pods
spec:
  clusterIP: None
  selector:
    app.kubernetes.io/name: kurra
    app.kubernetes.io/instance: kurra
  ports:
    - name: http
      port: 8080
    - name: registry
      port: 8443
```

```
resolvers cluster
    parse-resolv-conf

defaults
    mode http
    option forwardfor
    option httpchk GET /readyz
    timeout connect 5s
    timeout http-request 30s
    timeout client 10m
    timeout server 10m

frontend main
    bind :8080
    default_backend kurra

frontend registries
    bind :8443
    default_backend kurra-registries

backend kurra
    balance uri path-only
    hash-type consistent
    # hash-balance-factor 200
    server-template kurra 10 kurra-pods.kurra.svc.cluster.local:8080 check resolvers cluster init-addr none

backend kurra-registries
    balance hash base
    hash-type consistent
    # hash-balance-factor 200
    server-template kurra 10 kurra-pods.kurra.svc.cluster.local:8443 check port 8080 resolvers cluster init-addr none
```

- The main listener serves one hostname, so `balance uri path-only` is enough
  there. The registry listener serves many, so it hashes `base`, the `Host`
  header plus the path without the query (`balance hash` needs HAProxy 2.6 or
  later).
- `server-template` sets the most replicas HAProxy will use (10 here). The
  health check reads `/readyz` on port 8080 for both backends.
- `timeout server` is the read timeout above. `hash-balance-factor` goes in a
  `backend` or `defaults` section only.
- Add `ssl crt` to the binds to terminate TLS here (Docker clients need TLS for
  the registry hostnames), and list HAProxy in `KURRA_TRUSTED_PROXIES` so
  kurra believes its `X-Forwarded-For`.

## Image tags

The chart references the published, signed, SBOM-attested image
`ghcr.io/kurra-dev/kurra` — built, scanned, SBOM-attested (Syft, CycloneDX),
and signed (cosign, keyless OIDC) by this repo's own
`.github/workflows/release.yml` on every tagged release (see also `ci.yml`).
Set `image.tag` to a specific `vX.Y.Z` release tag for anything but a quick
trial, so upgrades are deliberate.

If you need to build the image yourself instead — e.g. mirroring it into
an air-gapped internal registry — that's a manual override, not the
default path:

```sh
# from the repo root, not deploy/ — -f is resolved relative to cwd,
# and the build context (kurra's whole source tree) is "."
docker build -f deploy/Dockerfile -t your-registry/kurra:vX.Y.Z .
```

(equivalent to `make container-build` from the repo root, retagged).

### Verifying the image

A signature only proves something when you pin who signed it. Release
images are signed by the release workflow at the tag; pass the identity
and issuer explicitly:

```sh
cosign verify ghcr.io/kurra-dev/kurra:vX.Y.Z \
  --certificate-identity https://github.com/kurra-dev/kurra/.github/workflows/release.yml@refs/tags/vX.Y.Z \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

```

Release images are multi-arch (`linux/amd64`, `linux/arm64`). The signature
covers the index and each platform's image; the CycloneDX SBOM is attested
on each platform's image, so verify it by that image's digest (listed by
`docker buildx imagetools inspect ghcr.io/kurra-dev/kurra:vX.Y.Z`):

```sh
cosign verify-attestation --type cyclonedx ghcr.io/kurra-dev/kurra@sha256:<platform digest> \
  --certificate-identity https://github.com/kurra-dev/kurra/.github/workflows/release.yml@refs/tags/vX.Y.Z \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Only releases are published: `latest` is the highest final release, but
pin a `vX.Y.Z` tag. A tag is a mutable pointer: for an immutable
deployment, pin the digest (`image.digest` in the Helm chart, or
`image: ghcr.io/kurra-dev/kurra@sha256:...` in compose) that you verified.
(Release signing has not run yet, so the exact certificate identity is
unconfirmed until the first release; the release job verifies it itself.)

### Verifying the chart

The release workflow signs the chart with the same identity as the image.
Verify the version you install, then pull it by the digest you verified:

```sh
cosign verify ghcr.io/kurra-dev/charts/kurra:X.Y.Z \
  --certificate-identity https://github.com/kurra-dev/kurra/.github/workflows/release.yml@refs/tags/vX.Y.Z \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

helm install kurra oci://ghcr.io/kurra-dev/charts/kurra@sha256:... -n kurra ...
```

The chart's version is the release without its `v`; its tag is `X.Y.Z`.

## Telemetry

Telemetry is off by default. With `KURRA_TELEMETRY=enabled` (`telemetry:
enabled` in the config file), each replica sends a daily usage report to
`https://telemetry.kurra.dev/v1/report`. The report covers the Kurra version,
which ecosystems were used and the number of organizations,
tenants and upstreams. It never includes package names, tenant or user names,
request contents or credentials. [`docs/telemetry.md`](../docs/telemetry.md)
lists every field and the schedule. A failed report never blocks startup or
a request.

On an enterprise build, the same report carries the license-revocation
check, so with telemetry disabled the license is never checked for
revocation.

## Metrics and alerts

Set `KURRA_METRICS_ADDR` (for example `:9090`) to serve Prometheus metrics at
`/metrics` on a second, unauthenticated listener; keep it off the public
network. Every metric is prefixed `kurra_`.

Request-path metrics carry a `tenant_id` label: cache hits and misses,
metadata responses, upstream fetch and wait times, fills, the spool's refusals,
refusals and backoff, transfers, inbound rate-limit rejections, the inbound
requests held and parked, and what fair queuing queues, holds and holds back
per tenant. A series exists per tenant that used the replica, so the series
count grows with the tenants. Replica resources (`cache.spool.bytes`,
`cache.fill.slots`, `cache.upstream_inflight.queued`), per-host state, storage
operations and background jobs have no tenant label.

Alert on `increase(kurra_goroutine_panics_total[10m]) > 0`. kurra recovers a
panic in the background work it runs (cold fills, advisory
fan-out, the invalidation subscriber, the telemetry reporter) and keeps
serving, so the counter and the `goroutine panicked` error log, which carries
the stack, are the only signs of it. The `name` label says which work:
`cache.fill`, `advisory.on_change`, `registries.seed_backfill`,
`invalidation.hub`, `telemetry.reporter`. The last two are restarted with a
1s-to-30s backoff; a rising count for either means a loop that keeps failing.

Every artifact body kurra streams (not a redirect to storage) is counted by how
it ended:

| Metric | What it measures |
|---|---|
| `kurra_transfer_active` | Bodies being sent now. |
| `kurra_transfer_sent_bytes_total` | Body bytes sent. |
| `kurra_transfer_duration_seconds` | Time from the request to the end of its body. |
| `kurra_transfer_ttfb_seconds` | Time from the request to the first body byte. |

All four carry `ecosystem` and `cache_status` (`hit`, `miss`, `hosted`,
`none`); the bytes and the duration also carry `terminator`, what ended the
transfer, and `phase`, how far it had got: `open` (before the first byte),
`data` (part way) or `last` (at the end). The terminators are `none` (sent
whole), `client` (the client went away), `client_timeout` (it stopped reading
for `KURRA_HTTP_WRITE_IDLE_TIMEOUT`), `upstream`, `upstream_timeout`,
`storage`, `storage_timeout`, `policy` and `integrity` (a check refused the
artifact; at the end of the body only for a tailed miss), `limit` (a
size or rate limit of kurra's own) and `shutdown` (kurra closed the
connection while stopping). A rise in `storage` or `upstream` against `none`
points at the backend; `client_timeout` at clients or a proxy in front of
kurra that stopped reading. A failure before the first byte is counted with
`phase="open"` and no bytes; a missing artifact is not counted.

## Enterprise

This covers the OSS image only. Enterprise self-hosted deployment is a
separate, privately-distributed path not covered here.

## Upgrading

```sh
# pin image.tag to the new release first
helm upgrade kurra deploy/helm/kurra -n kurra --reuse-values --set image.tag=vX.Y.Z
```

Database migrations run automatically at kurra's own startup — no
separate migration step (see the repo root `CLAUDE.md`).
