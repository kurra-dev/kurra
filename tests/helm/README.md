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
kurra's one shared listener, why that's necessary) and has the real
live verification. Nothing here duplicates that; this file is just the
Helm-specific upstream config and route paths.

## Local dev stack (recommended)

`make setup-dev` (once) then `make dev-up` seeds `cmd/devseed`'s
well-known upstreams — `ghcr.local.kurra.dev` → `ghcr.io` among them (see
`../docker/README.md`'s "Well-known upstreams" table for the full list)
and a real minted admin token (printed by `make dev-up` and saved to
`.dev-admin-token` at the repo root).
They're seeded with Ecosystem `"docker"`, but that's caching/metering
metadata only, not a routing key (`wellKnownOCIUpstreams`'s doc comment)
— a `helm` client authenticates and mirrors through one identically.
`:8081` is kurra's dedicated OCI-only port, always plain HTTP (see
`internal/config`'s `Config.OCIAddr` doc comment for why `helm login`
needs its own port, separate from `terraform login`'s `:8080`, both on
`localhost`):

```sh
echo "$KURRA_TOKEN" | helm registry login ghcr.local.kurra.dev:8081 \
  -u kurra --password-stdin --plain-http
```

**`--plain-http`, not `--insecure`, is what matters here.** `--insecure`
(`--insecure-skip-tls-verify` in newer Helm) only skips certificate
verification on a connection that's still TLS — kurra's `:8081` listener
never speaks TLS at all, so without `--plain-http` the login fails before
ever reaching kurra: `server gave HTTP response to HTTPS client`. Unlike
`docker`, Helm doesn't treat `localhost` as automatically insecure, so
`--plain-http` is required even for `localhost:8081`, let alone a real
hostname like `ghcr.local.kurra.dev`. Don't pass both flags together —
Helm v4 silently drops `--plain-http` whenever
`--insecure-skip-tls-verify` is also set, which breaks a plain-HTTP
registry the same way omitting `--plain-http` does. The flag needs Helm
3.13+; `helm registry login --help` shows whether your version has it.

There's no `helm repo add` step for an OCI registry — that command only
applies to the legacy index.yaml-style repos (see "Classic", under
virtual registries below). An OCI chart is addressed directly by its
`oci://` reference on pull/install, so login above is the entire setup:

```sh
helm pull oci://ghcr.local.kurra.dev:8081/therealgambo/k8s-charts/loki \
  --version 18.11.701+up18.11.7 --plain-http
```

Downloads a packaged chart .tgz (the copy already in this
directory came from exactly this command) — kurra served it by proxying
`GET /v2/therealgambo/k8s-charts/loki/...` straight through to the real
`ghcr.io/therealgambo/k8s-charts/loki`, the same digest-addressed
manifest+blob path any OCI pull takes; no credential is configured on
this upstream, so this only proves the public/anonymous-pull surface
(same caveat as `../docker/README.md`'s well-known-upstreams table).

Helm rewrites a `+` in a chart version to `_` for the OCI tag on push
(OCI tags don't allow `+`) and back again on pull/show — `--version`
above still takes the real chart version with the `+`; only a raw
`curl`/`docker`-style request against the tag directly needs the
`_`-encoded form (`.../manifests/18.11.701_up18.11.7`).

```sh
helm registry logout ghcr.local.kurra.dev:8081
```

tears the login back down, the same way `docker logout` does.

The dev stack above is the fastest path to a real, working example; the
rest of this file — a hand-created upstream and `curl` — still works
independently of `dev-up`, and remains useful for CI or a hostname/
upstream combination `cmd/devseed` doesn't seed.

See `../README.md` first for how to start the server and get a token, then
create an upstream under your tenant:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/upstreams \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"helm-charts","hostname":"acme-helm.kurra.test","upstream_host":"registry-1.docker.io","ecosystem":"helm"}'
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
kurra never inspects manifest content, only its digest/tag addressing,
so the media type inside is opaque to it either way.

## Run (curl)

```sh
TENANT_HOST=acme-helm.kurra.test

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://$TENANT_HOST:8080/v2/someorg/somechart/tags/list
# live-proxied, uncached

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 -o /dev/null -w "%{http_code}\n" \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  http://$TENANT_HOST:8080/v2/someorg/somechart/manifests/sha256:<digest>
# cache-through path — expect 502 against Docker Hub specifically, since
# it requires the WWW-Authenticate challenge flow kurra doesn't
# implement yet; see ../docker/README.md
```

Confirm with `../README.md`'s usage check — `Ecosystem` will be `"helm"`
(or whatever ecosystem you configured the upstream under) with
`CacheHitCount` incrementing, for any request that reaches a real 200 from
upstream.

`--debug` on a `helm registry login` shows the real distribution-spec
challenge round trip (`GET /v2/` → `401` +
`WWW-Authenticate: Bearer realm=".../v2/token"` → `GET /v2/token` with
Basic → `200` → `GET /v2/` with the Bearer token → `200`) — the same path
`docker login` takes through `withOCIAuth`/`ociTokenHandler`
(`internal/api/oci.go`), not a client-side no-op. A `helm pull
oci://<tenant-host>/<repo> --plain-http --version <ver>` against a
hand-created upstream sends exactly the request the `curl --resolve`
commands above construct — see `../docker/README.md` for what's been
verified with that equivalent real-client-shaped request, and why
hostname dispatch (not a per-mirror port) makes this reachable at all.

## Virtual (tenant-hosted) Helm registries

Everything above is pull-through *mirroring* — a hostname backed by one
real `upstream_host` kurra proxies/caches. A **virtual registry** is
the opposite: no upstream at all, kurra is the origin for whatever a
tenant pushes to it. See `enterprise/helmregistry`, `enterprise/manifesttag`,
`enterprise/helmchart`, and `enterprise/helmvirtual/oci.go`/
`enterprise/helmvirtual/classic.go`. Distinct resource from `/upstreams` — its own
`/helm-registries` endpoints — and, unlike a mirror, one hostname speaks
**two** independent protocols: OCI (`helm push`/`helm pull oci://...`)
and classic (`helm repo add` + `index.yaml`).

### Create a virtual registry

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"internal-charts","hostname":"acme-charts.kurra.test"}'
# 201 — no upstream_host: this is the whole point. Response includes
# oci_url ("oci://acme-charts.kurra.test") and classic_url
# ("https://acme-charts.kurra.test/") as copy-paste hints.
```

### OCI: push, pull, list, repoint

```sh
TENANT_HOST=acme-charts.kurra.test

helm push mychart-0.1.0.tgz oci://$TENANT_HOST/charts --plain-http
# POST blobs/uploads/ -> PUT blobs/uploads/<id>?digest=... (the chart
# layer), again for the config blob, then PUT manifests/0.1.0 —
# tag-addressed, which a mirror upstream rejects (see
# TestOCI_ManifestPut_RejectsTagAddressed) but a virtual registry accepts,
# upserting enterprise/manifesttag's tag->digest index.

helm pull oci://$TENANT_HOST/charts --version 0.1.0 --plain-http
# resolves the tag via the index, reads the manifest+blobs straight from
# storage (Gateway.GetDirect/PresignGet) — no upstream fetch, ever.

curl -s --resolve $TENANT_HOST:8080:127.0.0.1 \
  -H "Authorization: Bearer $KURRA_TOKEN" \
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
kurra takes uploads through its own admin API instead, multipart, a
`chart` field with the raw `.tgz`:

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id>/charts \
  -H "Authorization: Bearer $KURRA_TOKEN" \
  -F chart=@mychart-0.1.0.tgz
# 201 — parses Chart.yaml out of the archive, stores the blob, upserts
# enterprise/helmchart's classic catalog, and (best-effort, async) also
# synthesizes an OCI manifest so `helm pull oci://.../mychart --version
# 0.1.0` works immediately too — see enterprise/helmvirtual/sync.go. The
# OCI push above did the same in reverse: it's already listed in
# `GET .../charts` without this upload step.

helm repo add acme-charts https://$TENANT_HOST/ --username x --password "$KURRA_TOKEN"
# classic Helm repos have no bearer-challenge flow — plain HTTP Basic,
# verified the same way any kurra token is (withHelmClassicAuth).
helm repo update
helm search repo acme-charts/
helm install myrelease acme-charts/mychart --version 0.1.0
```

`GET /index.yaml` is generated on the fly from the classic catalog on
every request (no caching layer of its own); `GET
/charts/<name>/<version>.tgz` — not the traditional single-segment
`<name>-<version>.tgz` filename some repos use, since kurra controls
both ends and a chart name may itself contain hyphens — is what each
`index.yaml` entry's `urls` field points at.

```sh
curl -s -X GET http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id>/charts \
  -H "Authorization: Bearer $KURRA_TOKEN"
# confirms the upload landed in the classic catalog
```

### Deleting a registry

```sh
curl -s -X DELETE http://localhost:8080/api/v1/tenants/<tenant-id>/helm-registries/<registry-id> \
  -H "Authorization: Bearer $KURRA_TOKEN"
# 204 — cascades the hostname claim, the OCI tag index, and the classic
# catalog. A subsequent `helm pull`/`helm repo update` against the same
# hostname fails cleanly (no upstream to fall back to). Every blob and
# manifest the registry's charts referenced is deleted synchronously
# before the rows themselves are — see enterprise/helmvirtual/gc.go.
```
