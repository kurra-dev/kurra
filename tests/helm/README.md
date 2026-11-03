# Helm tests

Helm registries are registries of the registry model (see
`../../docs/helm/README.md` for the whole picture): a **mirror** is a pull-through
cache of an upstream, a **hosted** registry is a registry kurra is the origin
of. A registry with `"settings":{"oci":true}` is an OCI registry on its own
hostname (`<slug>.<registry base domain>`, served by the registry hostname
listener like Docker registries, see `../docker/README.md`); every other Helm
registry is a classic chart repository at `/helm/<slug>/`.

The real-client matrix drives all of it with Helm 4 and Helm 3 against an
isolated stack built from the committed tree:

- `make test-clients-run E=helm` (`tests/scripts/matrix/helm.sh`): hosted registries,
  OCI and classic.
- `make test-clients-run E=helm-mirror` (`tests/scripts/matrix/helm-mirror.sh`):
  classic mirrors of an `index.yaml` repository. A Helm OCI mirror shares its
  handler with the Docker mirror (`make test-clients-run E=oci`).

## The seeded OCI mirror

`make dev-up` seeds `quay-charts`, a Helm OCI mirror of Quay.io, into the default
tenant (`cmd/devseed`), so a chart such as cert-manager can be pulled straight away:

```sh
echo "$(cat .dev-admin-token)" | helm registry login quay-charts.local.kurra.dev -u kurra --password-stdin
helm pull oci://quay-charts.local.kurra.dev/jetstack/charts/cert-manager
```

Seeding happens only into an empty database, so a stack whose volumes already exist
needs the mirror created by hand (below) or its volumes reset.

## An OCI mirror by hand

See `../README.md` first for how to start the server and get a token, then create
a mirror under your tenant:

```sh
curl -s -X POST https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries \
  -H "Authorization: Bearer $KURRA_TOKEN" -H "Content-Type: application/json" \
  -d '{"ecosystem":"helm","kind":"mirror","slug":"ghcr","settings":{"oci":true},"upstream_url":"https://ghcr.io"}'
# 201 — the response carries the hostname (ghcr.<registry base domain>).
```

```sh
echo "$KURRA_TOKEN" | helm registry login ghcr.registry.example.com -u kurra --password-stdin
helm pull oci://ghcr.registry.example.com/therealgambo/k8s-charts/loki --version 18.11.701+up18.11.7
```

Helm rewrites a `+` in a chart version to `_` for the OCI tag on push (OCI tags
do not allow `+`) and back again on pull/show: `--version` takes the real chart
version with the `+`; only a raw `curl` request against the tag needs the
`_`-encoded form (`.../manifests/18.11.701_up18.11.7`).

`--debug` on a `helm registry login` shows the distribution-spec challenge round
trip (`GET /v2/` → `401` + `WWW-Authenticate: Bearer realm=".../v2/token"` →
`GET /v2/token` with Basic → `200` → `GET /v2/` with the Bearer token → `200`),
the same path `docker login` takes.

A plain-HTTP registry (a local test setup without a certificate) needs
`--plain-http` on `helm registry login` and `helm pull`, not `--insecure`:
`--insecure` only skips certificate verification on a connection that is still
TLS. Don't pass both flags together: Helm v4 silently drops `--plain-http`
whenever `--insecure-skip-tls-verify` is also set.

## Hosted Helm registries

Everything above is pull-through *mirroring*. A **hosted registry** is the
opposite: no upstream at all, kurra is the origin for whatever is pushed or
uploaded to it. It is created with the registries admin API, with an OCI view on
its own hostname (`helm push`, `helm pull oci://`) and a classic chart repository
at `/helm/<slug>/` (`helm repo add`, `index.yaml`, ChartMuseum upload).

### Create a hosted registry

```sh
curl -s -X POST https://kurra.local.kurra.dev/api/v1/tenants/<tenant-id>/registries \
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
