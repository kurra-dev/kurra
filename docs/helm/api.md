# Helm: API reference

Three API surfaces: kurra's admin (JSON) API for managing registries and their
charts, the OCI wire protocol on a registry's hostname, and the classic chart
repository under `/helm/<slug>/`. See [auth.md](auth.md) for what each
route requires.

## Admin API

All under `/api/v1/tenants/{tenantID}`, JSON in and out unless noted, gated by
`withAdminAuth` (Bearer) plus a per-route permission. Errors have the shared
envelope of `contributing/api.md`.

### Registries (shared with every ecosystem)

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries` | `registries:admin` | `{"ecosystem":"helm","kind":"hosted"\|"mirror","slug",...}`. `"settings": {"oci": true}` makes a registry addressed by hostname (the OCI view; it also has the classic repository); without it the registry is a path-addressed classic repository. A mirror needs `upstream_url` (and may name `upstream_credential_id`): a mirror with `"oci": true` fronts an OCI registry's host, one without it fronts a classic `index.yaml` repository's base URL. Settings of a hosted Helm registry: `gc_grace_hours`, `untagged_retention_days`. Settings of a classic mirror: `merge_pruned_versions` (bool, default false) and `chart_hosts` (up to 32 hosts, `host` or `host:port`); changes to either are audited, and `oci` cannot be changed after creation. The slug is global and never reused for an OCI registry, and a tenant's slug is one registry's whichever way it is addressed. |
| `GET`/`PATCH`/`DELETE` | `/registries[/{id}]` | | Update `strict_mode`, `retention_days`, `display_name`; removal is a soft delete. |
| `POST`/`GET`/`DELETE` | `/registries/{id}/reservations[...]` | `registries:admin` | Reserve chart-name prefixes (`acme-`). |

### Charts of a hosted registry

| Method | Path | Permission | Notes |
|---|---|---|---|
| `GET` | `/registries/{id}/helm-charts` | `helm:pull` | `{"data": [{name, version, repository, chart_digest, size_bytes, has_provenance, pushed_at}]}`: the live versions, the ones the index lists. |
| `POST` | `/registries/{id}/helm-charts` | `helm:publish` | Multipart, `chart` (the `.tgz`) and optional `prov`. In strict mode it needs a reservation. `201` with `{name, version, repository, chart_digest, size_bytes, has_provenance}`. `409` for a version that exists with other content, a removed version, a provenance file that would be dropped, or a chart name bound to another repository; `422` for something that is not a chart, a chart name that is not a valid OCI repository name, or a version that is not semantic; `413` past the size limit (`KURRA_HELM_MAX_CHART_BYTES`, 100 MiB). |
| `POST` | `/registries/{id}/helm-charts/remove` | `helm:delete` | `{"name","version","reason"}`. Soft-removes every manifest of the version and tombstones it. `404` if the registry never held it or it is removed already. |
| `POST` | `/registries/{id}/helm-charts/restore` | `registries:admin` | `{"name","version"}`. Within `retention_days`; `409` for a live, purged or expired version. Clears the tombstone. |
| `POST` | `/registries/{id}/helm-charts/purge` | `registries:hard_delete` | `{"name","version"}`. Irreversible; the version must be removed first (`409` if live). The tombstone becomes permanent. Allowed on a removed registry. |

## Wire protocol: OCI (`Host` = `<slug>.<registry base domain>`)

The distribution-spec API of a hosted registry is the one hosted Docker
registries serve (see [docs/docker/api.md](../docker/api.md)), with these
differences:

| Method | Path | Notes |
|---|---|---|
| `GET`/`HEAD` | `/v2/...` | Need `helm:pull`, not `oci:pull`. The version probe (`/v2/`) and `/v2/token` need only a valid token. A blob `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the blob is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. Manifests and `HEAD` are always streamed. See [README.md](README.md#delivery-mode). |
| `POST`/`PUT`/`PATCH` | uploads, `PUT /v2/{repo}/manifests/{ref}` | Need `helm:publish`. In strict mode the chart name (the last component of `{repo}`) must be reserved. A manifest push runs Helm's rules ([README.md](README.md)): `400 MANIFEST_INVALID` or `TAG_INVALID` for a malformed chart, `409 DENIED` for a version that changed, was removed, is bound to another repository or would drop provenance. |
| `DELETE` | `/v2/{repo}/manifests/{tag or digest}` | Needs `helm:delete`. Removes the chart version (every manifest it was pushed as) and tombstones it; deleting a tag does the same. |
| `DELETE` | `/v2/{repo}/blobs/{digest}` | Unlinks the blob from the repository; `409` while a manifest names it. Needs `helm:delete`. |

A **mirror** answers the read routes only (`405 UNSUPPORTED` for writes), with
`helm:pull`. A chart whose name a reservation of the organization's hosted
registries covers (the last segment of `{repo}`) is `403 DENIED` on every route
before the cache or the upstream is touched.

## Wire protocol: classic (`/helm/{slug}/` on the API host)

HTTP Basic (any user name, a kurra token as the password) or a bearer token.
`401` carries `WWW-Authenticate: Basic`. Errors are plain text, which Helm
prints; the ChartMuseum routes answer JSON `{"error": "..."}`. An OCI mirror (it
has no classic repository), an unknown, removed or another tenant's slug is
`404`. A classic mirror serves the read routes below from its upstream (see
[README.md](README.md#classic-mirror-a-mirror-without-oci)) and answers the
ChartMuseum routes with `405`.

| Method | Path | Permission | Notes |
|---|---|---|---|
| `GET`/`HEAD` | `/helm/{slug}/index.yaml` | `helm:pull` | The repository index of the live chart versions, newest first, with the chart metadata (keywords, maintainers, icon, ...), `digest` (sha256 of the archive, hex), `created` and `urls: [charts/<name>/<name>-<version>.tgz]`. A version the governance blocklist blocks is left out (as it is from the OCI tag list). Rebuilt when the registry's live versions or the blocked versions change, which every request checks. The `ETag` changes only when the list of live versions or what is blocked does (the `generated` time does not count), and a matching `If-None-Match` answers `304`; Helm itself does not send one, other clients do. |
| `GET`/`HEAD` | `/helm/{slug}/charts/{name}/{name}-{version}.tgz` | `helm:pull` | The chart archive, streamed, with the sha256 as its `ETag` (a matching `If-None-Match` answers `304`). `404` for a version that is removed or never published, or for a file name that is not `<name>-<version>.tgz` of the chart in the directory. |
| `GET`/`HEAD` | `/helm/{slug}/charts/{name}/{name}-{version}.tgz.prov` | `helm:pull` | The provenance file, `404` if the version has none. |
| `POST` | `/helm/{slug}/api/charts` | `helm:publish` | ChartMuseum upload: multipart `chart` and optional `prov`. `201 {"saved": true}`; refusals as for the admin upload, with `{"error": ...}` bodies. |
| `DELETE` | `/helm/{slug}/api/charts/{name}/{version}` | `helm:delete` | ChartMuseum removal, `200 {"deleted": true}`; `404` if there is no live version. |

On a **classic mirror** the same routes answer from the upstream:

| Route | Notes |
|---|---|
| `GET`/`HEAD` `/helm/{slug}/index.yaml` | The upstream's index with every chart URL rewritten to `charts/<name>/<name>-<version>.tgz`, reserved charts and versions a manual governance block refuses left out and, with `merge_pruned_versions`, the cached versions the upstream pruned added. `Content-Type: text/yaml`, a strong `ETag` (so `If-None-Match` answers `304`), `Cache-Control: no-cache`. Served stale with `Warning: 110` and `X-Kurra-Stale: true` when the upstream is down. `404` if the upstream has none, `502` if it refused kurra's credential or its document is not an index, `429`/`503` with `Retry-After` while it throttles and no copy exists. |
| `GET`/`HEAD` `.../charts/{name}/{name}-{version}.tgz` | Cache-through under the registry's prefix; fetched from the URL the index lists. `404` for a version the index does not list (and that is not cached), `403` for a reserved chart or a chart on a host not in `chart_hosts`, `502` for bytes that do not match the entry's digest. |
| `GET`/`HEAD` `.../charts/{name}/{name}-{version}.tgz.prov` | The provenance file next to the chart's URL, cached; `404` if there is none. |

Any other method on these routes is `405` with an `Allow` header.
