# Delivery mode

A registry's delivery mode decides how artifact bytes reach clients:

- **`proxy`** (the default): kurra streams every byte. Clients only ever talk to kurra, so it works on any network:
  behind egress allowlists, data perimeters and split DNS.
- **`redirect`**: a `GET` for a large artifact file is answered with a `307` to a short-lived presigned URL on the
  tenant's own storage, and the client downloads the bytes from storage. Everything else still streams through kurra.

This is the same control as Artifactory's Direct Cloud Storage Download, Harbor's `redirect.disable` and Quay's
`FEATURE_PROXY_STORAGE`. It is available in every edition, for mirror and hosted registries of every ecosystem whose
clients can follow such a redirect.

## Setting it

Set `delivery_mode` in a registry's settings (`POST` or `PATCH /api/v1/tenants/{tenant_id}/registries[/{id}]`), or in
the console's registry form:

```json
{ "settings": { "delivery_mode": "redirect" } }
```

A registry without its own value inherits the tenant's effective `delivery_mode` setting (`PUT
/api/v1/tenants/{tenant_id}/settings`; an organization's value, `PUT /api/v1/organizations/{org_id}/settings`, wins
over the tenant's), else `proxy`. A registry's own value always wins, in both directions. Removing the key from the
registry's settings goes back to inheriting. Changes are audited: `registry.delivery_mode` for a registry, the
settings-update events (which name the keys set) for a tenant or organization.

Every registry response carries what applies, read only:

```json
"delivery": { "mode": "redirect", "source": "tenant", "effective": "proxy",
              "reason": "This tenant's bucket has no public endpoint for clients to download from, so downloads stream through kurra." },
"delivery_capability": { "redirect": true, "redirectable_routes": ["package tarballs (<name>/-/<file>.tgz)"],
                         "always_proxied": ["package documents"] }
```

`effective` is `proxy`, with a reason and a warning on the registry, when redirect is configured but the registry's
clients or the tenant's storage can't do it. `GET /api/v1/delivery-capabilities` lists the capability of every
ecosystem and kind.

Setting `redirect` on a registry whose clients can't follow the redirect is refused with `422` `validation_error`,
field `settings.delivery_mode`, naming the client limitation.

Settings other than `delivery_mode` are checked against the registry's ecosystem and kind. Cargo, NuGet, Go, Composer and
RubyGems registries, and mirrors of npm, PyPI and Maven, have no other setting, so any other key is refused with `422`
`validation_error`, field `settings.<key>`. A registry that already holds such a key keeps working; send
`PATCH {"settings":{}}` to remove it.

## What redirects

Only a `GET` of an artifact file, cached in (or published to) the tenant's storage, at least `KURRA_REDIRECT_MIN_BYTES`
(1 MiB by default: below that the extra round trip costs more than the bytes), on storage that can presign. These
always stream through kurra:

- `HEAD` (a URL is signed for `GET` only);
- indexes, metadata, manifests, checksum files and signatures;
- objects under the minimum size;
- a mirror miss that is tailed (the bytes go to a client that checks their digest while the fill runs; see
  [the digest-pinned tail](gateway/flows.md#the-digest-pinned-tail));
- anything when the tenant's storage can't presign;
- anything for a client known to mishandle a redirect, recognised by its `User-Agent`: today only Yarn 1 on npm
  registries, which would send its registry token to storage too. Its bytes are metered as served.

A mirror miss is fetched, checked and stored first, and then redirected like a hit, unless it is tailed. Most misses
worth redirecting are tailed: an npm tarball, a PyPI file, an OCI blob, a Go module, a crate or a Terraform provider over
256 KiB whose size the upstream states. So the first request for such a file is usually answered `200` with the body,
streamed as it arrives, and only the next request, once the file is stored, gets the `307`. Maven, NuGet, RubyGems,
Composer, classic Helm, RPM and Alpine files are never tailed, so their first request is redirected once the fill commits.

| Ecosystem | Kind | Redirects | Always proxied | Note |
|---|---|---|---|---|
| Docker (OCI) | mirror, hosted | blobs (`/v2/<repository>/blobs/<digest>`) | manifests and tags | Clients verify the digest. |
| Helm (OCI) | mirror, hosted | blobs | manifests and tags | |
| Helm (classic) | mirror, hosted | nothing: **proxy only** | everything | Helm sends its credentials again to a redirect target on the same host and another port, and doesn't check a chart's digest. |
| PyPI | mirror, hosted | wheel and sdist files | simple index pages, `.metadata`, provenance | |
| npm | mirror, hosted | tarballs (`<name>/-/<file>.tgz`) | package documents, every tarball Yarn 1 asks for | Yarn 1 is streamed to automatically |
| Maven | mirror, hosted | jars and other artifact files | checksum files, `.asc`, POMs, `maven-metadata.xml` | |
| NuGet | mirror, hosted | `.nupkg` | `.nuspec`, service index and registration pages | kurra gives clients no checksum to verify a package against. |
| Cargo | mirror, hosted | crate downloads | the index | |
| Go | mirror, hosted | module zips (`@v/<version>.zip`) | `.info`, `.mod`, `list`, `latest`, checksum database requests | Needs an https storage endpoint. Hosted modules have no checksum database entry to verify against. |
| RubyGems | mirror, hosted | `gems/*.gem` | compact index and specs | |
| Composer | mirror, hosted | dist archives | package metadata | Mirrored metadata often carries no dist checksum. |
| Terraform | mirror, hosted | provider zips, module archives | `SHA256SUMS` and signatures, version listings | |
| apt | mirror, hosted | pool `.deb` files | `dists/`, `Release`, by-hash indexes | Needs an https storage endpoint. A mirror with a package deny list streams `.deb` files, because kurra reads each package's control file before serving it. |
| rpm | mirror, hosted | `.rpm`, `.drpm` | repodata | |
| apk | mirror, hosted | nothing: **proxy only** | everything | apk-tools sends its credentials again to the redirect target, which object storage rejects. |

The real-client matrix (`make test-clients`, see [tests/README.md](../tests/README.md)) checks each row with the
ecosystem's own clients.

## The redirect

```mermaid
sequenceDiagram
    participant C as Client
    participant K as kurra
    participant S as Storage (public endpoint)
    C->>K: GET artifact (with credentials)
    K->>K: authenticate, governance (deny, isolate, reputation)
    K->>K: object cached or published, size >= KURRA_REDIRECT_MIN_BYTES
    K-->>C: 307 Location: https://storage.example.com/bucket/key?X-Amz-...  (Cache-Control: no-store)
    C->>S: GET presigned URL (no kurra credentials)
    S-->>C: 200 bytes
```

- The URL is valid for `KURRA_PRESIGN_TTL` (15 minutes by default, at most 7 days; a bucket reached through an assumed
  AWS role signs for at most 45 minutes, the part of its one-hour session it can guarantee) and never outlives the
  credentials that signed it. Storage checks expiry when a request starts: a long download finishes after expiry, but a
  resumed `Range` request after expiry fails and the client asks kurra again.
- The URL is a bearer credential for that one object. kurra logs which host signed it, never the URL.
- Governance runs before the URL is minted, every time. A URL already issued stays valid until it expires: a block
  stops the next request, not a download already handed out.
- The redirect is metered as `bytes_redirected` in usage (the object's size), apart from `bytes_served`, the bytes kurra
  streamed.

## What redirect needs from clients' networks

- The tenant's bucket must have a **public endpoint** (see [storage.md](storage.md)). Without one kurra does not
  presign, and every download streams through kurra as with `proxy`; on AWS too, where it is the regional endpoint.
- Clients must reach that public endpoint over **https**. apt and the go command refuse a redirect from https to
  http, and a signed URL sent over http can be read on the wire.
- Egress rules must allow it. A network that only lets build agents reach kurra needs `proxy`.
- Proxies on the way must not rewrite the URL's query string or the `Host` header, or storage answers
  `SignatureDoesNotMatch`.
- A bucket policy that limits access by source address (`aws:SourceIp`, `aws:SourceVpce`) must allow the clients'
  addresses, not only kurra's.

When clients can't reach storage, switch the registry (or the tenant) to `proxy`: nothing else changes for them.
Customers whose networks block direct storage access run kurra inside their own network with `proxy`.

## Rotating pods during a download

With `proxy`, a download is held by the one kurra pod that serves it, so it ends when that pod stops (a rolling
update, a node drain, a kill). On `SIGTERM` the pod first fails its readiness check but keeps accepting and serving for
`KURRA_SHUTDOWN_ACCEPT_GRACE` (5 seconds by default), closing each connection after its response, so a request the
Service or ingress routes to it before it has dropped the pod is served rather than refused, and a client's next request
opens a connection to another pod. Then it refuses new connections and lets the requests in flight finish for
`KURRA_SHUTDOWN_DRAIN_TIMEOUT` (5 minutes by default, `shutdown.drainTimeout` in the Helm values); the grace does not
shorten that window. It is long because a cut download is fatal to several clients (see the table below), while a pod
with nothing in flight still exits within seconds. Background jobs keep their own, shorter `KURRA_SHUTDOWN_TIMEOUT`
(25 seconds), and the final writes get 5 seconds after the drain whenever it ends. A drain timeout of `0` gives requests
`KURRA_SHUTDOWN_TIMEOUT` less 5 seconds instead. A download that starts during the grace counts as in flight too. A
cold fill keeps running while the drain does, even once no request waits on it, and is stopped when the drain ends,
within those final 5 seconds; a request still waiting on it then gets a `503` with `Retry-After: 1` before any byte of
the file, or is reset like any other, and its retry reaches another pod. Neither counts against the upstream's health. A
response whose handler has finished still counts as in flight until the client has the last of its data: on Linux the
pod keeps the connection open until the kernel has delivered what is queued on it, inside the same window. A transfer
still running at the end of the window is cut with a connection reset, so the client fails at once and retries. The
orchestrator must wait for all of it: the Helm chart derives the pod's termination grace period (318 seconds by
default). A pod killed outright (`SIGKILL`, a lost node) cuts its
transfers without one: a client reading slowly can then wait for minutes on a connection that is already dead, until
its own keepalive gives up, so give long downloads a client-side read timeout.

What the client does next depends on what it can resume:

- **A cached file that streams**, of any ecosystem, states its `Content-Length` and answers a single `Range` request
  with `206`, so a client that retries from the byte it reached downloads only the rest. The Docker daemon does, and so
  do apt, which sends the `Last-Modified` kurra gave as `If-Range`, and pip, which resumes only when the response told
  it the size. kurra honours an `If-Range` only when it matches exactly and sends the whole file for any other
  validator. A file that is not cached yet is sent whole, from the fill, once committed or as it is tailed.

What the clients do on their own, as measured by cutting a download midway (npm 11.19, pip 26.2, Maven 3.9 with
Resolver 1.9, Go 1.27, Terraform 1.16, apk-tools 2.14; kurra cannot change any of it):

| Client | A request that fails before the body (reset, 5xx) | A body that breaks midway |
|---|---|---|
| Docker, apt | not measured | resumed with `Range` |
| pip | retried (5 times) | resumed with `Range` |
| composer, NuGet, Cargo, RubyGems, dnf | not measured | the file is fetched again from byte 0 |
| npm, Maven | retried (npm 2 times, Maven 3) | fails, no retry, never sends `Range` |
| Go, apk | not retried | fails, never sends `Range` |
| Terraform | metadata calls retried, the provider zip is not | fails, never sends `Range` |

For the clients that fail, a transfer that is cut stays cut, so the remedies are the ones below: let it finish
before the pod stops, or take the pod out of it with `redirect`. A retry of the whole command, such as a CI step
retry, starts from byte 0 and lands on a healthy pod.
- **A mirror miss** is fetched upstream before the first byte reaches the client, unless it is tailed, so a pod that
  stops during the fetch discards it and the retry starts the fetch again.
- **`redirect`** takes the pod out of the transfer once it has answered the `307`: the client downloads from storage,
  and rotating pods does not touch it, nor a resumed `Range` request, which storage answers too. Only cached files of
  at least `KURRA_REDIRECT_MIN_BYTES` redirect (see above), so manifests and misses still stream.
- **A buffering proxy** in front of kurra (nginx, ingress-nginx) can take a body off the pod faster than the client
  reads it. kurra sends `X-Accel-Buffering: yes` on bodies it checked whole before the first byte (cache hits,
  misses once stored, hosted files, console downloads), so the proxy holds them and a pod that stops
  afterwards cuts nothing, and `X-Accel-Buffering: no` on tailed misses, which stream before the fill's checks end and
  are cut when a check fails at the end, so that cut reaches the client. The proxy then needs a drain at least as long as
  kurra's when it is rolled; see the
  [chart README](../deploy/helm/kurra/README.md#ingress-buffering-and-timeouts) for the ingress-nginx settings.

To let longer transfers finish before a pod's connections are reset, raise the drain timeout (`shutdown.drainTimeout`
in the Helm values; the pod's termination grace period follows it). The cost is slower node drains and, during a
rollout, old pods that keep their resources while they finish downloads; lower it if that matters more. If requests
are still refused right after `SIGTERM`, your load balancer takes longer than the accept grace to drop a pod: raise
`shutdown.acceptGrace` rather than adding a pre-stop sleep, which delays the readiness failure and keeps connections
alive; the two add up.

A cut transfer is in the request log: `aborted=true` at warn level, with the `bytes` sent and the `range` the client
asked for, if any. Every streamed body's line also says how it ended: `terminator` (`none` when it was sent whole;
`client`, `client_timeout`, `upstream`, `upstream_timeout`, `storage`, `storage_timeout`, `policy`, `integrity`,
`limit` or `shutdown` otherwise), `phase` (`open` before the first byte, `data` part way, `last` at the end), `ttfb`,
the time from the request to the first byte, and `content_length`, the length the response declared, if any. A pod
whose drain ran out shows its cut transfers as `terminator=shutdown`. The shutdown lines `shutdown signal received`
(its `accept_grace` and `drain` are the windows above) and `registry listener shutdown timed out, forcing remaining
connections closed` mark the pod's side. The same outcomes are counted in the `kurra_transfer_*` metrics (see
[deploy/README.md](../deploy/README.md#metrics-and-alerts)).

## Clients that stop reading

A streamed body has no overall time limit: a large download over a slow link takes as long as it takes. What is
bounded is each write: when a client stops reading, so that kurra's write waits on a full connection for
`KURRA_HTTP_WRITE_IDLE_TIMEOUT` (90 seconds by default), kurra cuts the connection (`terminator=client_timeout`).
Without it a client that hangs while its connection stays up would hold the request, its storage read and a slot of
the tenant's concurrency limit until the connection died. A client that keeps reading, however slowly, is never cut,
and neither is one behind a proxy that reads only as fast as that client does.

A transfer that is cut part way, for any reason, is metered in `bytes_served` by the bytes kurra had sent.

## Integrity

With `proxy`, every byte passes through kurra. With `redirect`, the bytes come straight from the tenant's bucket, so
anyone who can write to that bucket can change what clients receive. Clients that verify a checksum kurra serves catch
that: OCI digests, PyPI index hashes, npm `dist.integrity`, Cargo index checksums, Go's checksum database (mirrors),
signed apt `Release` files, rpm repodata checksums, Terraform `SHA256SUMS`. NuGet packages, hosted Go modules and
Composer dists without a `shasum` have no such anchor: their integrity rests on trusting the bucket.
