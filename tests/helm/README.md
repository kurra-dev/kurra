# Helm (OCI) cache test

Validates the same implementation as `../docker/README.md`
(`internal/registry/oci`, `internal/api/oci.go`) under a `"helm"`-labeled
upstream instead of `"docker"` — Helm's OCI-based chart repositories speak
the identical OCI Distribution Spec wire protocol, just from a different
client and against `.tgz` chart layers instead of container image layers.
See the product scope doc's ecosystem-grouping table and `../docker/README.md`
for why these two ecosystems share one implementation.

**Read `../docker/README.md` first** — it covers the shared design
(tenant-configured upstreams as the allowlist, hostname-exact dispatch on
cachegate's one shared listener, why that's necessary) and has the real
live verification. Nothing here duplicates that; this file is just the
Helm-specific upstream config and route paths.

See `../README.md` first for how to start the server and get a token, then
create an upstream under your tenant:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/upstreams \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"helm-charts","hostname":"acme-helm.cachegate.test","upstream_host":"registry-1.docker.io","ecosystem":"helm"}'
```

(Or create both a `docker` and a `helm` upstream on different hostnames —
they share the same listener/port, unlike the earlier one-port-per-mirror
design; see `../docker/README.md`.)

## What's Helm-specific vs. shared with `../docker/README.md`

Same underlying code — `internal/registry/oci` and `internal/api/oci.go`
are shared verbatim between the two ecosystems, differing only in the
`ecosystem` value the upstream row was created with (used for caching and
metering). Nothing Helm-chart-specific (a chart's manifest config media
type, `application/vnd.cncf.helm.config.v1+json`, vs. an image's
`application/vnd.oci.image.config.v1+json`) needed separate verification —
cachegate never inspects manifest content, only its digest/tag addressing,
so the media type inside is opaque to it either way.

## Run (curl)

```sh
TENANT_HOST=acme-helm.cachegate.test

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/someorg/somechart/tags/list
# live-proxied, uncached

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/someorg/somechart/manifests/sha256:<digest>
# cache-through path — expect 502 against Docker Hub specifically, since
# it requires the WWW-Authenticate challenge flow cachegate doesn't
# implement yet; see ../docker/README.md
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"helm"`
(or whatever ecosystem you configured the upstream under) with
`CacheHitCount` incrementing, for any request that reaches a real 200 from
upstream.

## Run (`helm` CLI)

Point `acme-helm.cachegate.test` at wherever cachegate actually listens
(real DNS in a deployed environment; a local hosts-file entry here), then:

```sh
helm pull oci://acme-helm.cachegate.test/someorg/somechart --plain-http --version 1.0.0
```

sends exactly the request the `curl --resolve` commands above construct —
see `../docker/README.md` for what's been verified with that equivalent
real-client-shaped request, and why hostname dispatch (not a per-mirror
port) makes this reachable at all.
