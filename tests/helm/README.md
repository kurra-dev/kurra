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

## Hosted Helm registries

Everything above is pull-through *mirroring*. A **hosted registry** is the
opposite: no upstream at all, kurra is the origin for whatever is pushed or
uploaded to it. It is a registry of the registry model (see
`../../docs/helm/README.md` for the whole picture), created with the registries
admin API, with an OCI view on its own hostname (`helm push`, `helm pull
oci://`) and a classic chart repository at `/helm/<slug>/` (`helm repo add`,
`index.yaml`, ChartMuseum upload).

The real-client matrix drives all of it with Helm 4 and Helm 3 against an
isolated stack: `make test-clients-helm` (`tests/scripts/matrix/helm.sh`).

### Create a hosted registry

```sh
curl -s -X POST http://localhost:8080/api/v1/tenants/<tenant-id>/registries \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"ecosystem":"helm","kind":"hosted","slug":"acme","settings":{"oci":true}}'
# 201 — the response carries the hostname (acme.<registry base domain>). The
# registry is in strict mode: reserve a prefix of the chart names it will
# hold (POST .../registries/<id>/reservations {"pattern":"acme-"}) or turn
# strict mode off (PATCH .../registries/<id> {"strict_mode":false}).
```

### OCI: push, pull, remove

```sh
echo "$KURRA_TOKEN" | helm registry login acme.registry.example.com -u kurra --password-stdin
helm push acme-web-1.0.0.tgz oci://acme.registry.example.com/charts
helm pull oci://acme.registry.example.com/charts/acme-web --version 1.0.0
# Pushing the same chart again is accepted; a different chart with the same
# version is refused (409 DENIED); a removed version cannot be pushed again.
```

### Classic: `helm repo add`, upload

```sh
helm repo add acme https://kurra.example.com/helm/acme --username kurra --password "$KURRA_TOKEN"
helm repo update
helm search repo acme/
helm install myrelease acme/acme-web --version 1.0.0

# ChartMuseum-style upload, with an optional provenance file:
curl -u kurra:$KURRA_TOKEN -F chart=@acme-web-1.1.0.tgz -F prov=@acme-web-1.1.0.tgz.prov \
  https://kurra.example.com/helm/acme/api/charts
```

`index.yaml` is built from the registry's live tags on every request, so a
chart pushed with `helm push` is in it at once, and a removed version is gone
from it at once.

### Removing a registry or a chart version

`DELETE /api/v1/tenants/<tenant-id>/registries/<registry-id>` soft-deletes the
registry (restorable within its retention period). A chart version is removed,
restored and purged with `POST .../registries/<id>/helm-charts/remove`,
`/restore` and `/purge`; deleting a tag over OCI, or the ChartMuseum
`DELETE /helm/<slug>/api/charts/<name>/<version>`, removes the version too.
