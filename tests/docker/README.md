# Docker/OCI cache test

Validates cachegate's OCI Distribution Spec implementation
(`internal/registry/oci`, `internal/api/oci.go`), shared with `tests/helm`
since Docker images and OCI-based Helm charts speak the exact same wire
protocol — see the product scope doc's ecosystem-grouping table.

OCI has no single canonical upstream (unlike npm/PyPI/etc.), so a *tenant*
explicitly configures each upstream cachegate is willing to proxy on their
behalf — a row in `internal/upstream`, created via the admin API, not an
operator env var. That configured set is also cachegate's allowlist: it
will never fetch from any host that isn't one of these (an earlier version
took the registry host from the request path itself — an SSRF hole, see
the architecture doc). Each upstream gets its own **hostname**, matched
exactly against the request's `Host` header, at its own literal
`/v2/...` root — real `docker`/`helm` clients only ever address
`<host>/v2/...`, there's no such thing as a path prefix before `/v2/` in
the distribution spec, so a shared route keyed any other way could never
be reached by a real client regardless of auth. Unlike the one-port-per-
mirror design this replaced, every tenant's upstream shares the *same*
port as the rest of cachegate — only the hostname differs — so no per-
upstream listener or extra TLS cert is needed.

See `../README.md` first for how to start the server and get a token, then
create an upstream under your tenant:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/upstreams \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"docker-hub","hostname":"acme-docker.cachegate.test","upstream_host":"registry-1.docker.io","ecosystem":"docker"}'
```

There's no real DNS for `acme-docker.cachegate.test` in this environment —
every command below reaches the same `localhost:8080` cachegate is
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
cachegate:

```sh
curl -s --resolve acme-docker.cachegate.test:8080:127.0.0.1 \
  -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://acme-docker.cachegate.test:8080/v2/library/alpine/tags/list
```

```
401
```

This is the actual proof hostname dispatch works: the request landed on
cachegate's one shared listener, `NewHostRouter` matched `Host:
acme-docker.cachegate.test` against the tenant's configured upstream row,
and routed it to the OCI distribution-spec handler for `registry-1.docker.io`
— confirmed by the response being Docker Hub's own `401` +
`WWW-Authenticate` challenge (see below), not a 404 (unmatched host) or a
cachegate-level auth rejection (missing/invalid token).

## What else has been verified

- The exact JSON/header shapes of a real OCI manifest index, a child
  manifest, and `tags/list`, fetched from Docker Hub
  (`registry-1.docker.io/v2/library/alpine`) — manually completing the
  challenge-response flow with `curl`. Confirms manifests reference their
  blobs by bare digest only (`"digest":"sha256:..."`), never an absolute
  URL — why `internal/api/oci.go` doesn't rewrite manifest bodies the way
  `npm.go` rewrites tarball URLs.
- Auth layering and upstream relay, live: without a cachegate token, a
  matched-hostname request 401s directly (cachegate's own check). With
  one, the request reaches Docker Hub and Docker Hub's own `401` +
  `WWW-Authenticate: Bearer realm="https://auth.docker.io/token",
  service="registry.docker.io",scope="repository:library/alpine:pull"` is
  relayed back — real registries do require the challenge flow even for
  public images, confirmed live, so cachegate can't complete a real fetch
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
TENANT_HOST=acme-docker.cachegate.test

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/
# version probe, live-proxied. cachegate's own auth passes; expect 401
# from Docker Hub next (no challenge flow implemented yet — see above).

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/library/alpine/tags/list
# live-proxied, uncached — same upstream-auth limitation

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/library/alpine/manifests/sha256:<digest>
# cache-through path — 502, since upstream 401s (see above)
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"docker"`
(or whatever ecosystem you configured the upstream under) with
`CacheHitCount` incrementing, for any request that reaches a real 200 from
upstream — none does against Docker Hub in this environment (see above); a
registry allowing anonymous public reads would complete this end-to-end.

## Run (`helm`/`docker` CLI)

Point the tenant's upstream hostname at wherever cachegate actually
listens — via real DNS in a deployed environment, or a local
`/etc/hosts`/`--add-host` entry pointing it at `127.0.0.1` here — then
`helm pull oci://<hostname>/library/alpine --plain-http --version latest`
sends exactly the request curl --resolve constructed above. Not run with
an actual `helm`/`docker` binary in this pass (see "What's been verified"
above for the equivalent real-client-shaped proof); blocked past routing
on upstream auth (Docker Hub requires the challenge flow) and on
cachegate's own auth scheme (bearer-only, `helm registry login` sends
Basic).
