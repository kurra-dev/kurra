# Helm (OCI) cache test

Validates the same implementation as `../docker/README.md`
(`internal/registry/oci`, `internal/api/oci.go`) under the `"helm"`
ecosystem name instead of `"docker"` — Helm's OCI-based chart repositories
speak the identical OCI Distribution Spec wire protocol, just from a
different client (`helm`/`oras`-style) and against `.tgz` chart layers
instead of container image layers. See the product scope doc's
ecosystem-grouping table and `../docker/README.md` for why these two
ecosystems share one implementation.

**Read `../docker/README.md`'s two caveats first** — both apply here
unchanged: no WWW-Authenticate challenge-response flow (cachegate accepts
only a pre-issued bearer token, upstream fetches are anonymous-only), and
the `/oci/helm/{registry}/v2/{path...}` route shape has `{registry}`
*before* `/v2/`, which no real OCI client — `helm` included — can ever be
configured to send, since `/v2/` is hardcoded as the literal API root
immediately after the host in every client implementation. `helm pull`
does support a `--plain-http` flag (unlike `docker`, which needs a
daemon-level config change), so the TLS half of the problem is actually
easier to get past for Helm than for Docker — but the route-shape mismatch
blocks it regardless.

These routes are also not yet wired into `internal/api/router.go` — see
`../docker/README.md`'s note on that.

See `../README.md` first for how to start the server and get a token.

## What's been verified

Same underlying code as `../docker/README.md` — `internal/registry/oci`
and `internal/api/oci.go` are shared verbatim between the two ecosystems,
differing only in the `Ecosystem` string used for caching/metering
(`"docker"` vs. `"helm"`). See that README's "What's been verified"
section; everything there (real Docker Hub manifest/tag shapes, this
package's Go tests including a real-listener `curl` round-trip, the
plain-HTTP `docker pull` timeout check) covers this ecosystem's code path
too. Nothing Helm-specific (a real Helm OCI chart's manifest config media
type, `application/vnd.cncf.helm.config.v1+json` vs. an image's
`application/vnd.oci.image.config.v1+json`) needed separate verification —
cachegate never inspects manifest content, only its digest/tag addressing,
so the media type inside is opaque to it either way.

`helm` v4.2.3 is installed in this environment; it was not run against
cachegate, for the route-shape reason above rather than any missing
binary.

## Run (curl, once routes are wired)

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/helm/registry-1.docker.io/v2/someorg/somechart/tags/list
# live-proxied, uncached

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/helm/registry-1.docker.io/v2/someorg/somechart/manifests/sha256:<digest>
# cache miss, then repeat for a hit — same shape as ../docker/README.md's
# manifest-by-digest example; expect a 502 in this environment specifically
# because Docker Hub 401s the anonymous upstream fetch, not because
# anything ecosystem-specific is broken
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"helm"`
with `CacheHitCount` incrementing, for any request that actually reaches a
200 from upstream.

## Run (helm CLI — not achievable in this environment)

Not attempted, for the route-shape reason above: `helm pull
oci://<host>/<chart> --plain-http` can only ever request
`<host>/v2/<chart>/manifests/<ref>` — there's no way to make it emit a
`/oci/helm/{registry}` prefix before `/v2/`.
