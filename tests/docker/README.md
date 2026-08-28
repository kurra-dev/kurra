# Docker/OCI cache test

Validates cachegate's OCI Distribution Spec implementation
(`internal/registry/oci`, `internal/api/oci.go`), shared with `tests/helm`
since Docker images and OCI-based Helm charts speak the exact same wire
protocol — see the product scope doc's ecosystem-grouping table.

OCI has no single canonical upstream (unlike npm/PyPI/etc.), so an
operator explicitly configures each mirror cachegate is willing to proxy —
`CACHEGATE_OCI_MIRRORS`, a comma-separated `name:port:upstream-host` list.
That configured set is also cachegate's allowlist: it will never fetch
from any host that isn't one of these (an earlier version took the
registry host from the request path itself — an SSRF hole, see
the architecture doc). Each mirror gets its **own dedicated listening
port** at its own literal `/v2/...` root, because real `docker`/`helm`
clients only ever address `<host>/v2/...` — there's no such thing as a
path prefix before `/v2/` in the distribution spec, so a shared route on
the main port could never be reached by a real client regardless of auth
(confirmed empirically below).

See `../README.md` first for how to start the server and get a token, then
also set (before starting the server):

```sh
export CACHEGATE_OCI_MIRRORS=docker:5401:registry-1.docker.io
```

## What's been verified with a real client (`helm`, `--plain-http`)

```sh
helm pull oci://localhost:5401/library/alpine --plain-http --version latest
```

```
Error: GET "http://localhost:5401/v2/library/alpine/tags/list": response status code 401: Unauthorized
```

This is the actual proof the routing fix works: `helm` — real, unmodified
OCI client code — constructed `GET http://localhost:5401/v2/library/alpine/tags/list`
on its own and the request reached cachegate, which routed and processed
it (rejecting it for having no `Authorization` header at all — this
`helm pull` sent no credentials). Under the old design this request could
never have been *constructed* by a real client in the first place.

Tried `helm registry login localhost:5401 --plain-http -u x
--password-stdin` with a cachegate token as the password next: also 401,
but a **different, precise finding** — `helm registry login` authenticates
by sending the credentials as HTTP Basic on a probe request
(`GET /v2/`), not bearer. `withOCIAuth` only accepts bearer. This is a
real, separate gap from the routing problem (now fixed) — the next step
for real `docker`/`helm` CLI support is either accepting Basic here too
(mirroring `withPypiAuth`/`withMavenAuth`) or implementing the full
`WWW-Authenticate` challenge-response flow real registries use, neither of
which is done yet.

## What else has been verified

- The exact JSON/header shapes of a real OCI manifest index, a child
  manifest, and `tags/list`, fetched from Docker Hub
  (`registry-1.docker.io/v2/library/alpine`) — manually completing the
  challenge-response flow with `curl`. Confirms manifests reference their
  blobs by bare digest only (`"digest":"sha256:..."`), never an absolute
  URL — why `internal/api/oci.go` doesn't rewrite manifest bodies the way
  `npm.go` rewrites tarball URLs.
- Auth layering and upstream relay, live: without a cachegate token, the
  mirror port 401s directly (cachegate's own check). With one, the request
  reaches Docker Hub and Docker Hub's own `401` +
  `WWW-Authenticate: Bearer realm="https://auth.docker.io/token",...` is
  relayed back — real registries do require the challenge flow even for
  public images, confirmed live, so cachegate can't complete a real fetch
  against Docker Hub yet regardless of the routing fix.
- `internal/registry/oci`'s `Adapter.Fetch` and `internal/api/oci.go`'s
  handlers (routing, caching, auth), via this package's own Go tests
  (`internal/registry/oci/oci_test.go`, `internal/api/oci_test.go`).
- The old path-prefixed routes (`/oci/docker/{registry}/v2/...`) are
  confirmed gone from the main router (404) — not just deprecated, removed
  — so the SSRF vector they had is closed structurally, not filtered.

## Run (curl)

```sh
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:5401/v2/
# version probe, live-proxied. cachegate's own auth passes; expect 401
# from Docker Hub next (no challenge flow implemented yet — see above).

curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:5401/v2/library/alpine/tags/list
# live-proxied, uncached — same upstream-auth limitation

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:5401/v2/library/alpine/manifests/sha256:<digest>
# cache-through path — 502, since upstream 401s (see above)
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"docker"`
(or whatever name you configured the mirror under) with `CacheHitCount`
incrementing, for any request that reaches a real 200 from upstream —
none does against Docker Hub in this environment (see above); a registry
allowing anonymous public reads would complete this end-to-end.

## Run (`helm` CLI)

See "What's been verified with a real client" above — reachable and
routed correctly; blocked on upstream auth (Docker Hub requires the
challenge flow) and on cachegate's own auth scheme (bearer-only, `helm`
sends Basic via `registry login`).
