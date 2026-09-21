# Docker/OCI cache test

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up` from the repo root brings up
the whole stack — postgres, valkey, a throwaway registry, and kurra
itself as one container with a dedicated OCI-only port (`:8081` — see
`internal/config`'s `Config.OCIAddr` doc comment for why `docker login`
needs a separate port from `terraform login`'s `:8080`, both on
`localhost`) — and seeds a real minted admin token (`cmd/devseed`,
printed by `make dev-up` and saved to `.dev-admin-token` at the repo
root) plus a `docker` upstream pointing at that registry. No manual
`upstreams` admin-API call:

```sh
echo "$KURRA_TOKEN" | docker login localhost:8081 -u kurra --password-stdin  # $KURRA_TOKEN = the dev-up token above
docker pull localhost:8081/library/hello-world:latest
docker push localhost:8081/library/hello-world:latest
```

Confirmed working live: `docker login`/`docker pull`/`docker push` all
succeed. The push exercises the same Bearer flow as pull on the
blob-upload routes; the final tag-addressed manifest `PUT` still 400s
("manifest push must be digest-addressed") — a pre-existing, unrelated
scope boundary, see this file's "Push" section below, not a `dev-up`
regression. `make dev-down` tears the stack down (keeps volumes — data
persists across a down/up cycle, same as `make dev-db`).

### Well-known upstreams (real Docker Hub/GHCR/Quay/registry.k8s.io traffic)

`cmd/devseed` also seeds a `docker` upstream row per well-known public
registry (`wellKnownOCIUpstreams`) alongside the throwaway-registry one
above, pointed at real upstream traffic — useful for exercising kurra's
real outbound challenge-response fetch
(`internal/registry/oci.Adapter.fetch`, [auth.md](auth.md)) end-to-end
rather than against the anonymous local registry:

| Upstream | Hostname | Real registry |
|---|---|---|
| docker-hub | `dockerhub.local.kurra.dev` | `registry-1.docker.io` |
| ghcr | `ghcr.local.kurra.dev` | `ghcr.io` |
| quay | `quay.local.kurra.dev` | `quay.io` |
| registry-k8s-io | `registryk8s.local.kurra.dev` | `registry.k8s.io` |

`docker`/`helm` have no flag to send a `Host` header that differs from
the address they actually dial, so each hostname has to genuinely
resolve to kurra's container — but unlike the `localhost` upstream
above, an `/etc/hosts` entry doesn't do that reliably: `docker pull`'s
DNS lookup happens inside `dockerd`, which (Docker Desktop) runs in its
own Linux VM with its own resolver, never the macOS host's
`/etc/hosts`. `*.local.kurra.dev` is real, publicly-resolvable DNS
kurra owns, wildcarded to `127.0.0.1`, so it resolves identically from
either side with zero local setup:

```sh
echo "$KURRA_TOKEN" | docker login dockerhub.local.kurra.dev:8081 -u kurra --password-stdin
docker pull dockerhub.local.kurra.dev:8081/library/alpine:latest
```

No credential is configured on any of these upstreams, so only their
public/anonymous-pull surface works (see [auth.md](auth.md)'s anonymous
branch) — enough to validate the pull-through cache path, not private
image access.

The rest of this file — the standalone `./example/run.sh` walkthrough and
the `curl` walkthroughs below — still work independently of `dev-up`, and
remain useful for CI or testing without the full compose stack.

## What this validates

Validates kurra's OCI Distribution Spec implementation
(`internal/registry/oci`, `internal/api/oci.go`), shared with `tests/helm`
since Docker images and OCI-based Helm charts speak the exact same wire
protocol — see the product scope doc's ecosystem-grouping table.

OCI has no single canonical upstream (unlike npm/PyPI/etc.), so a *tenant*
explicitly configures each upstream kurra is willing to proxy on their
behalf — a row in `internal/upstream`, created via the admin API, not an
operator env var. That configured set is also kurra's allowlist: it
will never fetch from any host that isn't one of these (an earlier version
took the registry host from the request path itself — an SSRF hole, see
the architecture doc). Each upstream gets its own **hostname**, matched
exactly against the request's `Host` header, at its own literal
`/v2/...` root — real `docker`/`helm` clients only ever address
`<host>/v2/...`, there's no such thing as a path prefix before `/v2/` in
the distribution spec, so a shared route keyed any other way could never
be reached by a real client regardless of auth. Unlike the one-port-per-
mirror design this replaced, every tenant's upstream shares the *same*
port as the rest of kurra — only the hostname differs — so no per-
upstream listener or extra TLS cert is needed.

See `../README.md` first for how to start the server and get a token, then
create an upstream under your tenant:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/upstreams \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"docker-hub","hostname":"acme-docker.kurra.test","upstream_host":"registry-1.docker.io","ecosystem":"docker"}'
```

There's no real DNS for `acme-docker.kurra.test` in this environment —
every command below reaches the same `localhost:8080` kurra is
actually listening on, spoofing the `Host` header (`curl --resolve` or an
explicit `Host:` header) the way a real deployment's wildcard DNS/cert
would resolve it for a real client. See the architecture doc's design
decisions for why hostname (not port) is the dispatch key.

## What's been verified with a real client's request shape (`curl --resolve`)

`helm`/`docker` have no flag to dial one address while sending a different
`Host` header, so without real wildcard DNS pointed at this environment,
`curl --resolve <hostname>:<port>:<ip>` is the equivalent real-client
proof: it forces exactly the DNS resolution a real deployment's wildcard
record would do, then lets the OS-level HTTP client (not a hand-rolled
request) construct and send the request over it — the same code path
`helm`/`docker` would take once real DNS resolves the tenant's hostname to
kurra:

```sh
curl -s --resolve acme-docker.kurra.test:8080:127.0.0.1 \
  -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://acme-docker.kurra.test:8080/v2/library/alpine/tags/list
```

```
401
```

This is the actual proof hostname dispatch works: the request landed on
kurra's one shared listener, `NewHostRouter` matched `Host:
acme-docker.kurra.test` against the tenant's configured upstream row,
and routed it to the OCI distribution-spec handler for `registry-1.docker.io`
— confirmed by the response being Docker Hub's own `401` +
`WWW-Authenticate` challenge (see below), not a 404 (unmatched host) or a
kurra-level auth rejection (missing/invalid token).

## What else has been verified

- The exact JSON/header shapes of a real OCI manifest index, a child
  manifest, and `tags/list`, fetched from Docker Hub
  (`registry-1.docker.io/v2/library/alpine`) — manually completing the
  challenge-response flow with `curl`. Confirms manifests reference their
  blobs by bare digest only (`"digest":"sha256:..."`), never an absolute
  URL — why `internal/api/oci.go` doesn't rewrite manifest bodies the way
  `npm.go` rewrites tarball URLs.
- Auth layering and upstream relay, live: without a kurra token, a
  matched-hostname request 401s directly (kurra's own check). With
  one, the request reaches Docker Hub and Docker Hub's own `401` +
  `WWW-Authenticate: Bearer realm="https://auth.docker.io/token",
  service="registry.docker.io",scope="repository:library/alpine:pull"` is
  relayed back — real registries do require the challenge flow even for
  public images, confirmed live, so kurra can't complete a real fetch
  against Docker Hub yet regardless of the routing.
- An unrelated `Host` (no configured upstream) falls through to the normal
  router untouched — confirmed both for a route that exists there
  (`/healthz`, 200) and one that doesn't (`/v2/`, 404 — not routed as OCI
  at all).
- `internal/registry/oci`'s `Adapter.Fetch` and `internal/api/oci.go`'s
  handlers (routing, caching, auth), via this package's own Go tests
  (`internal/registry/oci/oci_test.go`, `internal/api/oci_test.go`).
- The old path-prefixed routes (`/oci/docker/{registry}/v2/...`) and the
  per-mirror-port design that replaced them are both confirmed gone.

## Run (curl)

```sh
TENANT_HOST=acme-docker.kurra.test

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://$TENANT_HOST:8080/v2/
# version probe, live-proxied. kurra's own auth passes; expect 401
# from Docker Hub next (no challenge flow implemented yet — see above).

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://$TENANT_HOST:8080/v2/library/alpine/tags/list
# live-proxied, uncached — same upstream-auth limitation

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://$TENANT_HOST:8080/v2/library/alpine/manifests/sha256:<digest>
# cache-through path — 502, since upstream 401s (see above)
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"docker"`
(or whatever ecosystem you configured the upstream under) with
`CacheHitCount` incrementing, for any request that reaches a real 200 from
upstream — none does against Docker Hub in this environment (see above); a
registry allowing anonymous public reads would complete this end-to-end.

## Working example (real `docker pull`)

`./example/run.sh` stands up a local, anonymous OCI registry (standing in
for Docker Hub/ghcr.io/a private ECR, so the example doesn't depend on
real upstream auth — see "What's been verified" above for that separate,
still-real limitation) and a *containerized* kurra instance in front
of it, seeds a test image, and registers the registry as a tenant
upstream. Requires `KURRA_TOKEN`/`KURRA_TENANT_ID` exported per
`../README.md`'s prerequisites:

```sh
export KURRA_TOKEN=cg_...
export KURRA_TENANT_ID=...
./example/run.sh
```

It prints the exact commands to run — a real `docker login` followed by a
real `docker pull`:

```sh
echo "$KURRA_TOKEN" | docker login localhost:8081 -u kurra --password-stdin
docker pull localhost:8081/library/hello-world:latest
docker run --rm localhost:8081/library/hello-world:latest   # confirms the pulled image actually runs
```

`docker login`'s first move is an unauthenticated `GET /v2/`, so it's
docker itself — not a flag — that decides to drive the new
challenge-then-token-endpoint dance below rather than sending Basic
straight away. Confirm that's really what happened independently of
docker's opaque internals:

```sh
curl -sD - http://localhost:8081/v2/ | grep -i www-authenticate
# WWW-Authenticate: Bearer realm="http://localhost:8081/v2/token",service="localhost:8081"

curl -s -u kurra:$KURRA_TOKEN http://localhost:8081/v2/token
# {"token":"cg_...","access_token":"cg_...","token_type":"bearer","expires_in":3600,...}
```

The script also pushes the pulled image straight back, to exercise the
same Bearer flow on the blob-upload routes:

```sh
docker push localhost:8081/library/hello-world:latest
```

Blob uploads succeed; the final tag-addressed manifest `PUT` 400s with
"manifest push must be digest-addressed" — expected, not a regression.
See `ociManifestPutHandler`'s doc comment and the "Push" section below
for that pre-existing, unrelated scope boundary.

Tear down with `docker rm -f kurra-example kurra-example-registry`.

**Why kurra runs as a container here, not `make run`'s bare host
process**: Docker Desktop treats a registry on `localhost`/`127.0.0.1` as
insecure automatically (plain HTTP or an unverified cert, no
`insecure-registries` config needed) — but only for a *published container
port*. Docker's own daemon runs inside Desktop's Linux VM; a bare process
listening on the Mac host's `localhost` (what `make run` starts) is
reachable from the Mac's own shell but not from that VM, so `docker pull`
against it just hangs. A container published with `-p` gets a listener
Docker Desktop forwards from *both* the VM's and the Mac's `localhost`, so
`docker pull localhost:8081/...` reaches it. `make container-build`
already exists for this; `run.sh` just uses it. Any real deployment
addresses kurra by its real DNS hostname over real TLS, where none of
this loopback-specific plumbing applies.

Getting this working end-to-end surfaced three small, genuinely-useful
gaps beyond routing, all now fixed (see `internal/api/oci.go`):

- **`ociMirrorHandler` hardcoded `https://` for every upstream fetch.**
  `ociUpstreamScheme` now uses `http://` for a loopback (or Docker's own
  `host.docker.internal`) upstream host — a real tenant's upstream is
  never one of those, so this never affects production traffic. It exists
  because Go's certificate verification on Darwin doesn't honor
  `SSL_CERT_FILE` the way Linux does, so trusting a local registry's
  self-signed cert from kurra's own process isn't practical without
  altering the host's system trust store.
- **`withOCIAuth` only accepted a bearer token.** It now also accepts
  HTTP Basic with the token as the password (any username), and
  challenges a 401 with the real OCI distribution-spec header —
  `WWW-Authenticate: Bearer realm="…/v2/token",service="…"[,scope="…"]` —
  pointing clients at a `/v2/token` endpoint (`ociTokenHandler`) that
  re-verifies whatever credential it's given and echoes it back as a
  bearer token, so `docker login localhost:8081 -u kurra
  --password-stdin` (and `helm registry login`, which sends the same
  thing) authenticates a real client the same way GHCR/ECR/etc. do — see
  the architecture doc's OCI design-decision bullets for why the
  endpoint echoes rather than mints a new token.
- **The cached (digest-addressed) manifest path never set
  `Content-Type`.** `serveArtifactWithAdapter`'s unbuffered `io.Copy` had
  no chance to — headers must be set before the first write. A real
  `docker pull` rejects a manifest served that way ("unsupported manifest
  media type"). `ociManifestGetHandler` now reads the (always small)
  manifest into memory first, sniffs its own declared `mediaType`, and
  serves that.

**Still a real, separate gap, not fixed here**: a `HEAD` request against a
tag-addressed manifest 404s (only `GET`/`PUT` are handled) — harmless in
practice, since real clients fall back to `GET` on a failed `HEAD`, and
that's exactly what happens during the pull above, but worth fixing
alongside real upstream auth if this path gets built out further.

## Push (tenant-owned bucket, monolithic blob upload)

A blob GET redirects (307) to a presigned URL when the resolved
`storage.Store` supports it (a tenant's own bucket via `PUT
/tenants/{id}/bucket`, or an operator-configured default S3/rustfs
backend) — otherwise falls back to the existing fully-proxied path
unchanged. `POST .../blobs/uploads/` + `PUT
.../blobs/uploads/<uuid>?digest=...` (monolithic push only — no chunked
upload) and digest-addressed `PUT .../manifests/sha256:<hex>` (no
tag-addressed push) are net new; see `internal/api/oci.go`'s
`ociUploadInitHandler`/`ociUploadFinalizeHandler`/`ociManifestPutHandler`
doc comments and the architecture doc for the scope boundaries. Push
requires `tenancy.RoleMember` or higher — the first place RBAC gates the
ecosystem fetch path rather than only the admin API.

Covered by `internal/api/oci_test.go`'s `TestOCI_BlobGet_Redirects*`,
`TestOCI_BlobUpload*`, `TestOCI_ManifestPut_*`, and
`TestOCI_Push_ReadOnlyTokenForbidden`, and by
`internal/storage/s3/s3_test.go` against a real local rustfs (`make
dev-rustfs && make test-s3`), including the checksum-binding a presigned
PUT relies on. **Not yet verified**, and needed before shipping this to
real traffic:

- Whether a real `docker push`/`oras push`/`crane push`/`helm push`
  client's HTTP stack actually replays the finalize `PUT`'s body across
  the 307 redirect (not every client library does this for a non-GET
  method) — and whether each tolerates S3's bare `200 OK` in place of the
  spec's `201` + `Docker-Content-Digest`.
- STS `AssumeRole` against a real cross-account AWS setup (two real IAM
  roles per the trust-policy/bucket-policy templates `PUT
  .../tenants/{id}/bucket` returns) — rustfs doesn't meaningfully exercise
  this, only the S3 API surface.
