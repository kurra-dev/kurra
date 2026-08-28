# Helm (OCI) cache test

Validates the same implementation as `../docker/README.md`
(`internal/registry/oci`, `internal/api/oci.go`) under a `"helm"`-named
mirror instead of `"docker"` — Helm's OCI-based chart repositories speak
the identical OCI Distribution Spec wire protocol, just from a different
client and against `.tgz` chart layers instead of container image layers.
See the product scope doc's ecosystem-grouping table and `../docker/README.md`
for why these two ecosystems share one implementation.

**Read `../docker/README.md` first** — it covers the shared design (mirror
config as an allowlist, one dedicated port per mirror, why that's
necessary) and has the real live verification, done with `helm` itself
since it (unlike `docker`) has a `--plain-http` flag that doesn't need any
Docker Desktop daemon config changes. Nothing here duplicates that; this
file is just the Helm-specific mirror config and route paths.

See `../README.md` first for how to start the server and get a token, then
also set (before starting the server):

```sh
export CACHEGATE_OCI_MIRRORS=helm:5402:registry-1.docker.io
```

(Or run both `docker` and `helm` mirrors together —
`CACHEGATE_OCI_MIRRORS=docker:5401:registry-1.docker.io,helm:5402:registry-1.docker.io`
— they're independent ports on the same server, as in
`../docker/README.md`'s live verification.)

## What's Helm-specific vs. shared with `../docker/README.md`

Same underlying code — `internal/registry/oci` and `internal/api/oci.go`
are shared verbatim between the two ecosystems, differing only in the
`Ecosystem`/mirror name used for caching and metering. Nothing Helm-chart-specific
(a chart's manifest config media type,
`application/vnd.cncf.helm.config.v1+json`, vs. an image's
`application/vnd.oci.image.config.v1+json`) needed separate verification —
cachegate never inspects manifest content, only its digest/tag addressing,
so the media type inside is opaque to it either way.

## Run (curl)

```sh
curl -s -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:5402/v2/someorg/somechart/tags/list
# live-proxied, uncached

curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://localhost:5402/v2/someorg/somechart/manifests/sha256:<digest>
# cache-through path — expect 502 against Docker Hub specifically, since
# it requires the WWW-Authenticate challenge flow cachegate doesn't
# implement yet; see ../docker/README.md
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"helm"`
(or whatever name you configured that mirror under) with `CacheHitCount`
incrementing, for any request that reaches a real 200 from upstream.

## Run (`helm` CLI)

```sh
helm pull oci://localhost:5402/someorg/somechart --plain-http --version 1.0.0
```

Same result as `../docker/README.md`'s live verification: `helm`
correctly constructs and sends the request to cachegate (proving the
routing fix), blocked from completing on cachegate's own bearer-only auth
and, past that, on Docker Hub requiring the challenge flow. See that file
for the exact commands and output.
