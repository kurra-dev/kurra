# Docker/OCI cache test

Validates cachegate's OCI Distribution Spec implementation
(`internal/registry/oci`, `internal/api/oci.go`), shared with `tests/helm`
since Docker images and OCI-based Helm charts speak the exact same wire
protocol — see the product scope doc's ecosystem-grouping table.

**Two caveats, bigger than the usual "unverified auth scheme" gap** — read
both before expecting a real `docker pull` to work here:

1. **No WWW-Authenticate challenge-response flow.** Real registries
   (Docker Hub, ghcr.io, quay.io, ...) 401 an unauthenticated request with
   `WWW-Authenticate: Bearer realm="...",service="...",scope="..."`; the
   client fetches a token from `realm` and retries. cachegate's
   `withOCIAuth` only accepts a bearer token handed to it directly — it
   does not run this dance, and `internal/registry/oci`'s own upstream
   fetch is always anonymous. Confirmed for real against both Docker Hub
   and ghcr.io (see "What's been verified" below): both 401 every
   unauthenticated request, including for public images, so cachegate
   cannot fetch from either upstream as implemented. This mirrors
   `tests/nuget/README.md`'s auth-scheme caveat, but is a bigger gap —
   NuGet's is "probably the wrong header shape", this is "the flow isn't
   implemented at all".
2. **The route shape itself isn't reachable by a real client, independent
   of auth.** Every OCI client (`docker`, `helm`, `oras`, `containerd`)
   hardcodes requests as `<host>[:port]/v2/<repo>/...` — nothing can ever
   precede `/v2/` in the path (it's the literal API root per the spec).
   Because cachegate is one proxy in front of *many* possible upstream
   registries, its routes are `/oci/docker/{registry}/v2/{path...}` —
   `{registry}` sits *before* `/v2/`, which no real client can be
   configured to send. Reaching cachegate's actual routes below is only
   possible with `curl`, not `docker pull`/`helm pull` pointed at
   cachegate directly. Making real CLIs work would need cachegate to run
   one listener per upstream registry (host- or port-keyed, not
   path-keyed) rather than the shared multi-registry path scheme used
   here.

Point 1 alone would block real Docker Hub/ghcr.io traffic; point 2 means
that's moot anyway for this pass. Both are pre-existing, known gaps to
close before real `docker`/`helm` CLI support is in scope — not bugs.

**Also note**: these routes are not yet wired into `internal/api/router.go`
(a separate integration pass wires in all five new ecosystems' routes at
once — see the top-level task this shipped under). The commands below
assume routes have been added matching the shape documented in
`internal/api/oci.go`'s doc comment:

```
GET /oci/docker/{registry}/v2/{path...}
GET /oci/helm/{registry}/v2/{path...}
```

See `../README.md` first for how to start the server and get a token.

## What's been verified

- The exact JSON/header shapes of a real OCI manifest index, a child
  manifest, and `tags/list`, fetched from Docker Hub
  (`registry-1.docker.io/v2/library/alpine`) — manually completing the
  challenge-response flow with `curl` to get there. Confirms manifests
  reference their blobs by bare digest only (`"digest":"sha256:..."`),
  never an absolute URL — which is why `internal/api/oci.go` doesn't
  rewrite manifest bodies the way `npm.go` rewrites tarball URLs.
- `internal/registry/oci`'s `Adapter.Fetch` (blob and digest-addressed
  manifest) and `internal/api/oci.go`'s handlers (routing, caching,
  auth), via this package's own Go tests
  (`internal/registry/oci/oci_test.go`, `internal/api/oci_test.go`) —
  including one run through a real `httptest.Server` TCP listener hit by
  an actual `curl` subprocess, not just Go's in-process request/recorder.
- `docker pull` against a plain-HTTP local listener, to confirm the
  Docker Desktop behavior the task flagged as likely: it timed out
  attempting a TLS handshake rather than falling back to HTTP, consistent
  with Docker Desktop requiring an `insecure-registries` daemon-level
  config entry before it will speak plain HTTP to any host. That daemon
  config was deliberately **not** changed — it's a system-wide Docker
  Desktop setting, out of scope for a code change, and per point 2 above
  wouldn't produce a request cachegate's routes could serve regardless.

## Run (curl, once routes are wired)

```sh
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/docker/registry-1.docker.io/v2/
# version probe, live-proxied — still needs a cachegate token even though
# the spec's own version-check endpoint is unauthenticated: withOCIAuth
# wraps the whole route (probe included), not just the artifact paths.
# Expect 401 from Docker Hub itself next (no challenge flow) once past
# cachegate's own auth.

curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/docker/registry-1.docker.io/v2/library/alpine/tags/list
# live-proxied, uncached — will also 401 from upstream, per the auth gap above

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/docker/registry-1.docker.io/v2/library/alpine/manifests/sha256:<digest>
# cache miss — 502, since upstream 401s (see caveats)

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:8080/oci/docker/registry-1.docker.io/v2/library/alpine/blobs/sha256:<digest>
# same, repeated once cached, would confirm hit/miss via usage — but only
# reachable at all against a registry that allows anonymous pulls, which
# neither Docker Hub nor ghcr.io do (confirmed above)
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be
`"docker"` with `CacheHitCount` incrementing, for any request that
actually reaches a 200 from upstream (see caveats — none did in this
environment).

## Run (docker CLI — not achievable in this environment)

Not attempted beyond the plain-HTTP timeout check above, for the reasons
in both caveats: even past the Docker Desktop TLS restriction, `docker
pull` cannot address `/oci/docker/{registry}/...` — it can only ever
request `<cachegate-host>/v2/...`, which would require cachegate to
front exactly one upstream registry per listener rather than the
path-based multi-registry scheme implemented here.
