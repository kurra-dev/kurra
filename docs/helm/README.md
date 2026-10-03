# Helm

Helm registries for charts: what `helm push`, `helm pull oci://`, `helm repo
add`, `helm repo update` and `helm install` speak. A tenant has any number of
Helm registries, each either **hosted** (kurra is the origin of the charts
pushed or uploaded to it) or a **mirror** (a pull-through cache in front of an
OCI-based chart registry). A registry is never both.

A hosted registry has two views of one set of charts:

- **OCI**, on a hostname of its own, `<slug>.<registry base domain>`: `helm
  registry login`, `helm push` and `helm pull oci://` address `/v2/` at the root
  of a host and accept no path prefix, exactly as Docker clients do. The
  registry hostname listener (`internal/registries/hostlistener`) resolves the
  request's `Host` to the registry row and hands it to `api.NewOCIHostHandler`,
  which dispatches by the registry's kind. The charts are OCI artifacts in the
  hosted OCI engine (`internal/ociregistry`), with the Helm config media type.
- **Classic**, at `/helm/<slug>/` on the API host: `helm repo add <name>
  https://<kurra host>/helm/<slug> --username x --password <token>`, the
  `index.yaml` repository index, chart downloads and a ChartMuseum-style upload.
  The index is built from the registry's live OCI tags on every request, so a
  chart pushed with `helm push` is in `helm repo update` at once, and one
  uploaded to the classic repository is in `helm pull oci://`.

A registry created with `"settings": {"oci": true}` has both. A registry created
without it has no hostname and no OCI view: it is a path-addressed classic chart
repository (it needs no registry base domain), served at the same
`/helm/<slug>/` URL, with the charts stored the same way.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Running it

Hostname-addressed registries need `KURRA_REGISTRY_BASE_DOMAIN` and
`KURRA_REGISTRY_LISTEN_ADDR` set, a wildcard DNS name and certificate
(`*.<base domain>`) and are otherwise set up as described in
[docs/docker](../docker/README.md#running-the-listener).

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, a hosted registry needs a license
that includes hosted registries):

```json
{"ecosystem": "helm", "kind": "hosted", "slug": "acme", "settings": {"oci": true}}
```

New hosted registries are in **strict mode**: a chart is accepted only if a
reservation of the registry covers its name (see [Namespace and
trust](#namespace-and-trust)). Reserve a prefix of the chart names the registry
will hold, or turn strict mode off, before publishing:

```sh
curl -X POST -H "Authorization: Bearer $KURRA_ADMIN_TOKEN" -d '{"pattern":"acme-"}' \
  https://kurra.example.com/api/v1/tenants/$TENANT/registries/$REGISTRY/reservations
```

Then publish and consume, with OCI:

```sh
echo "$KURRA_TOKEN" | helm registry login acme.registry.example.com -u kurra --password-stdin
helm package ./acme-web                       # acme-web-1.0.0.tgz
helm push acme-web-1.0.0.tgz oci://acme.registry.example.com/charts
helm pull oci://acme.registry.example.com/charts/acme-web --version 1.0.0
```

and with the classic repository:

```sh
helm repo add acme https://kurra.example.com/helm/acme --username kurra --password "$KURRA_TOKEN"
helm repo update
helm install web acme/acme-web
# Upload without OCI: a multipart form, `helm cm-push` and curl both do it.
curl -u kurra:$KURRA_TOKEN -F chart=@acme-web-1.0.0.tgz -F prov=@acme-web-1.0.0.tgz.prov \
  https://kurra.example.com/helm/acme/api/charts
```

`helm registry login` takes the host only, never a path. The classic repository
URL is the one place a path appears.

## Current features

- **Hosted OCI registry**: `helm push`, `helm pull oci://` and `helm show`
  against the registry hostname, over the same engine, wire handler and
  conformance as hosted Docker registries: monolithic, chunked and mounted
  uploads, tags with pagination, ranged blob reads, `DELETE`. Bytes live in the
  tenant's bucket under the registry's key prefix.
- **Classic chart repository** at `/helm/<slug>/`: `index.yaml`, chart download
  at `charts/<name>/<name>-<version>.tgz` (the index entries carry that URL
  relative to the repository) and the provenance file next to it at
  `charts/<name>/<name>-<version>.tgz.prov`, which `helm pull --verify` and `helm
  install --verify` fetch. The file is named `<name>-<version>.tgz` because Helm
  saves a downloaded chart under the file name of its URL, and the chart name
  in the directory above it keeps a hyphenated name from being ambiguous. The
  index digest is the sha256 of the chart archive.
  Charts are streamed, never redirected, so a client that re-sends its
  credentials across a same-host redirect never meets one.
- **Upload without OCI**: `POST /helm/<slug>/api/charts` (the ChartMuseum
  API, `chart` and optional `prov` form files, `201 {"saved": true}`) and the
  admin API's `POST .../registries/{id}/helm-charts`, which answers with the
  repository the chart landed in. `DELETE /helm/<slug>/api/charts/<name>/<version>`
  is the ChartMuseum removal.
- **Helm's rules**, enforced on every manifest the registry accepts, whether it
  arrives by `helm push`, the classic upload or the admin API:
  - The chart name is the last component of its repository (`oci://host/team/web`
    holds the chart `web`), the version is a semantic version, and the tag is the
    version with a plus sign written as an underscore (`1.2.3+build.7` is tagged
    `1.2.3_build.7`), as Helm pushes it.
  - The chart archive's `Chart.yaml` must agree with the chart config the
    manifest declares, and the manifest must have the Helm config media type and
    one chart layer, plus at most one provenance layer. Anything that is not a
    Helm chart is refused (`MANIFEST_INVALID`), except a manifest with a
    `subject`, which is an artifact attached to another, such as a signature.
  - **A published version is immutable.** Pushing the same chart again is
    accepted (`helm package` of unchanged files gives a new manifest every time,
    because Helm records a creation time in it, so the manifest digest is not the
    identity; the chart layer's digest is). A version that exists with other
    content is refused with `409 DENIED`, in every repository of the registry.
    Build metadata is not a different version (`1.0.0+a` and `1.0.0+b` are one).
  - **A chart name lives in one repository of its registry**, fixed by its
    first push. Pushing `mychart` to `team-a/mychart` and then to
    `team-b/mychart` is refused. The classic upload puts a known name where it
    lives and a new name in the repository of its own name.
  - **Provenance can be added but not dropped.** A push that adds a `.prov` to a
    published version is accepted; one that has none while the live version has
    one is refused with `provenance exists for <name> <version>`.
  - The classic upload and the admin upload refuse chart names that are not
    valid OCI repository names (Helm itself allows `MyChart`; `helm push` cannot
    push it) with a `422` that names the rule.
  - A version is published when its **tag** is. A push that stops after the
    manifest by digest claims nothing and never shows in the index.
- **Removal and restore** with Helm's own semantics, below. **Namespace
  controls**: strict mode and reservations, below.
- **Entitlement**: creating a hosted registry and every way of publishing (a
  push, an upload, starting a blob upload) need a license that includes hosted
  registries, checked per request. Reads, `helm pull`, the index, removals,
  restores and purges never do, so an organization whose license lapsed keeps
  serving and can still remove what it has.

## Removing and restoring

Helm has no protocol yank or deprecate. Removal is the only way a version
leaves a registry, and it is a soft delete:

- `DELETE /v2/<repo>/manifests/<tag or digest>` (what `oras manifest delete`
  and `crane delete` send), `DELETE /helm/<slug>/api/charts/<name>/<version>` and
  the admin API's `POST /registries/{id}/helm-charts/remove` all remove the
  **chart version**: every manifest it was pushed as (a push with and without
  provenance makes two). A removed version answers `404` at once on
  `index.yaml`, on the chart and provenance downloads and on every `helm pull
  oci://`, by tag and by digest. Unlike a Docker registry, deleting a tag
  removes the version, because there is nothing else to unlist it with.
- A removal writes a **version tombstone** on the chart name and the canonical
  version. The version cannot be published again, under any repository, until an
  administrator **restores** it
  (`POST /registries/{id}/helm-charts/restore`): that brings every manifest back
  within the registry's `retention_days` and clears the tombstone.
- **Purge** (`POST .../helm-charts/purge`, `registries:hard_delete`) deletes the
  removed version's manifests for good and turns its tombstone permanent: it can
  never be restored or published again. The registry's garbage collection does
  the same to a removal whose retention period has ended, and deletes the blobs
  nothing refers to once their grace period has passed (the registry settings
  `gc_grace_hours` and `untagged_retention_days` apply as for Docker).
- Removal, restore and purge never check the license.
- **Clients keep what they downloaded.** Helm 4 caches downloaded charts and
  serves them with no request after the registry answers 404, and any client
  that already pulled a chart has its copy. A removal does not reach them.

## Namespace and trust

- **Strict mode** (default on for a hosted registry) accepts a chart only if a
  reservation of the registry covers its name; the refusal is `403 DENIED` in the
  registry protocol's error shape, so `helm push` prints it after "error from
  registry". A reservation is a literal prefix of the **chart name**, the last
  component of the repository, whatever the repository path is: `acme-` covers
  `charts/acme-web`. Reservations are unique across the organization's hosted
  registries.
- **Ever-hosted record**: every chart name published to a hosted registry is
  recorded for the tenant. A Helm chart is named by a repository-qualified
  reference, so the record does not make mirrors refuse the name; explicit
  reservations still do.
- **Provenance** (`.prov`) is stored and served as pushed; kurra does not verify
  it. `helm pull --verify` and `helm install --verify` verify it client-side
  against the keyring they are given.

## Mirrors

A mirror is a pull-through cache of an OCI-based Helm registry: the same code as
Docker mirrors (`internal/registry/oci`, `internal/api/oci.go`), labelled `helm`.
A mirror created in the registries model is addressed by hostname and served
through the same dispatch as every OCI registry; a mirror created through the
older upstreams API (`POST /upstreams`, `"ecosystem": "helm"`) is routed by the
`Host` of its upstream row. Digest-addressed manifest and blob GETs are cached,
tag-addressed manifest GETs and `tags/list` are live-proxied, and a mirror
accepts no pushes (`405 UNSUPPORTED`). A mirror's reads need `helm:read`.

## Missing features / known gaps

- **No classic mirror.** A mirror can only front an OCI-based Helm registry:
  nothing proxies a third-party `index.yaml` repository (a ChartMuseum
  instance, a GitHub Pages repository).
- **No SLSA/in-toto build provenance ingestion.** A chart pushed alongside an
  attestation lands as an ordinary extra manifest, unexamined.
- **No per-repository RBAC.** Reading and pushing are tenant-wide permissions
  (`helm:read`, `helm:push`), not scoped to a repository or chart name.
- **The OCI view needs a registry base domain.** Without one only
  path-addressed (classic) registries can be created.
- The real-client matrix (`make test-clients-helm`) runs Helm 4.3.0 and Helm 3.17.3
  through login, push, pull, show, repo add, update, search, pull and template.
  Everything else it checks (removal, restore, strict mode, immutability and
  provenance) runs with Helm 4; `helm install --verify` is not run, because
  verifying needs a signed chart and a keyring, which is the client's side.
