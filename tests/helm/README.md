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

## `helm registry login`/`logout` — confirmed working live

Against `make dev-up`'s stack (the seeded `docker` upstream on
`localhost:8081` — ecosystem is metering/caching metadata only, not a
routing key, so it authenticates a helm client identically):

```sh
helm registry login localhost:8081 -u cachegate --password-stdin --plain-http <<< "$CACHEGATE_TOKEN"
helm registry logout localhost:8081
```

Both succeed (`Login Succeeded` / `Removing login credentials for
localhost:8081`). `--plain-http` is required — unlike `docker`, `helm`
doesn't treat `localhost` as insecure automatically, and without it login
fails with `server gave HTTP response to HTTPS client` before ever
reaching cachegate. `--debug` on the login shows the real distribution-spec
challenge round trip (`GET /v2/` → `401` +
`WWW-Authenticate: Bearer realm=".../v2/token"` → `GET /v2/token` with
Basic → `200` → `GET /v2/` with the Bearer token → `200`) — the same path
`docker login` takes through `withOCIAuth`/`ociTokenHandler`
(`internal/api/oci.go`), not a client-side no-op.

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

## Virtual (tenant-hosted) Helm registries

Everything above is pull-through *mirroring* — a hostname backed by one
real `upstream_host` cachegate proxies/caches. A **virtual registry** is
the opposite: no upstream at all, cachegate is the origin for whatever a
tenant pushes to it. See `internal/helmregistry`, `internal/manifesttag`,
`internal/helmchart`, and `internal/api/helmregistry_oci.go`/
`helmregistry_classic.go`. Distinct resource from `/upstreams` — its own
`/helm-registries` endpoints — and, unlike a mirror, one hostname speaks
**two** independent protocols: OCI (`helm push`/`helm pull oci://...`)
and classic (`helm repo add` + `index.yaml`).

### Create a virtual registry

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"internal-charts","hostname":"acme-charts.cachegate.test"}'
# 201 — no upstream_host: this is the whole point. Response includes
# oci_url ("oci://acme-charts.cachegate.test") and classic_url
# ("https://acme-charts.cachegate.test/") as copy-paste hints.
```

### OCI: push, pull, list, repoint

```sh
TENANT_HOST=acme-charts.cachegate.test

helm push mychart-0.1.0.tgz oci://$TENANT_HOST/charts --plain-http
# POST blobs/uploads/ -> PUT blobs/uploads/<id>?digest=... (the chart
# layer), again for the config blob, then PUT manifests/0.1.0 —
# tag-addressed, which a mirror upstream rejects (see
# TestOCI_ManifestPut_RejectsTagAddressed) but a virtual registry accepts,
# upserting internal/manifesttag's tag->digest index.

helm pull oci://$TENANT_HOST/charts --version 0.1.0 --plain-http
# resolves the tag via the index, reads the manifest+blobs straight from
# storage (Gateway.GetDirect/PresignGet) — no upstream fetch, ever.

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  http://$TENANT_HOST:8080/v2/charts/tags/list
# served from the tag index directly, not live-proxied (there's nothing to
# proxy to).

helm push mychart-0.1.0.tgz oci://$TENANT_HOST/charts --plain-http
# repush the same tag with different content, then pull again — the newer
# digest wins (an UpsertTag, same "repointing a tag is normal" posture as
# any registry).
```

### Classic: upload, `helm repo add`, install

Chart upload has no client-native protocol for a plain index.yaml repo
(that's what ChartMuseum's `helm cm-push` plugin exists to work around) —
cachegate takes uploads through its own admin API instead, multipart, a
`chart` field with the raw `.tgz`:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id>/charts \
  -H "Authorization: Bearer $CACHEGATE_TOKEN" \
  -F chart=@mychart-0.1.0.tgz
# 201 — parses Chart.yaml out of the archive, stores the blob, upserts
# internal/helmchart's classic catalog, and (best-effort, async) also
# synthesizes an OCI manifest so `helm pull oci://.../mychart --version
# 0.1.0` works immediately too — see helmregistry_catalog_sync.go. The
# OCI push above did the same in reverse: it's already listed in
# `GET .../charts` without this upload step.

helm repo add acme-charts https://$TENANT_HOST/ --username x --password "$CACHEGATE_TOKEN"
# classic Helm repos have no bearer-challenge flow — plain HTTP Basic,
# verified the same way any cachegate token is (withHelmClassicAuth).
helm repo update
helm search repo acme-charts/
helm install myrelease acme-charts/mychart --version 0.1.0
```

`GET /index.yaml` is generated on the fly from the classic catalog on
every request (no caching layer of its own); `GET
/charts/<name>/<version>.tgz` — not the traditional single-segment
`<name>-<version>.tgz` filename some repos use, since cachegate controls
both ends and a chart name may itself contain hyphens — is what each
`index.yaml` entry's `urls` field points at.

```sh
curl -s -X GET http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id>/charts \
  -H "Authorization: Bearer $CACHEGATE_TOKEN"
# confirms the upload landed in the classic catalog
```

### Deleting a registry

```sh
curl -s -X DELETE http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id> \
  -H "Authorization: Bearer $CACHEGATE_TOKEN"
# 204 — cascades the hostname claim, the OCI tag index, and the classic
# catalog. A subsequent `helm pull`/`helm repo update` against the same
# hostname fails cleanly (no upstream to fall back to). Every blob and
# manifest the registry's charts referenced is deleted synchronously
# before the rows themselves are — see internal/api/helmregistry_gc.go.
```
