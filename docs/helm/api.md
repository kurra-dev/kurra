# Helm — API reference

Two API surfaces: kurra's own admin (JSON) API for managing mirrors
and virtual registries, and the wire protocols real Helm tooling speaks
against a resolved hostname. See [auth.md](auth.md) for what each column
in the "Auth" tables means and what role each route requires.

## Admin API

All under `/api/v1/tenants/{tenantID}`, JSON in/out, gated by
`withAdminAuth` (Bearer) plus per-route RBAC. `sameTenant` additionally
requires the caller's own token to belong to `tenantID`.

### Mirrors (shared with Docker — `/upstreams`)

| Method | Path | Role | Notes |
|---|---|---|---|
| `POST` | `/upstreams` | `member` | `{"name","hostname","upstream_host","ecosystem":"helm"}`. 409 on a hostname already claimed by any upstream or virtual registry. Counts against `MaxUpstreams`. |
| `GET` | `/upstreams` | `read_only` | Lists both `docker`- and `helm`-labelled upstreams. |
| `DELETE` | `/upstreams/{upstreamID}` | `admin` | Drops the row and its hostname claim; does **not** GC any cached blobs (a mirror's cache is just that — a cache, safe to leave and let expire/be re-fetched). |

### Virtual registries (`/helm-registries`)

| Method | Path | Role | Notes |
|---|---|---|---|
| `POST` | `/helm-registries` | `admin` | `{"name","hostname"}` — no `upstream_host`. Returns `oci_url` (`oci://<hostname>`) and `classic_url` (`https://<hostname>/`) as copy-paste hints. 409 on hostname collision. Counts against the same `MaxUpstreams` quota as mirrors. |
| `GET` | `/helm-registries` | `read_only` | Lists the tenant's virtual registries. |
| `GET` | `/helm-registries/{registryID}` | `read_only` | 404 if not found or not owned by `tenantID`. |
| `DELETE` | `/helm-registries/{registryID}` | `admin` | Synchronously GCs every blob/manifest the registry's rows reference, then deletes the registry row (cascades hostname claim, tag index, chart catalog). See [flows.md](flows.md). |
| `GET` | `/helm-registries/{registryID}/charts` | `read_only` | Lists the classic catalog — includes charts that arrived via `helm push oci://...` too, once synced. |
| `POST` | `/helm-registries/{registryID}/charts` | `member` | Multipart, field `chart` = raw `.tgz` (≤64MB). Parses `Chart.yaml`, stores the blob, upserts the classic catalog, and asynchronously synthesizes an OCI manifest so the chart is `helm pull oci://...`-able too. Re-uploading the same name+version overwrites. |

## Wire protocol — mirror (`Host` = a tenant's configured mirror hostname)

Identical implementation to Docker/OCI (`internal/api/oci.go`) — see
`tests/docker/README.md` for the full reference. Summarized here for the
Helm-specific parts (media types, and which requests are cached vs.
live-proxied):

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/v2/` | no | Reachability probe — answered by kurra itself once auth passes, never proxied upstream (see [auth.md](auth.md)). |
| `GET`/`POST` | `/v2/token` | — | Distribution-spec token exchange; see [auth.md](auth.md). |
| `GET` | `/v2/{repo}/tags/list` | no | Always live-proxied — mutable by nature. |
| `GET` | `/v2/{repo}/manifests/{tag}` | no | Live-proxied; a tag can be repointed upstream at any time. |
| `GET` | `/v2/{repo}/manifests/sha256:...` | yes | Digest-addressed, immutable — cache-first through `cache.Gateway`. |
| `PUT` | `/v2/{repo}/manifests/sha256:...` | — | Push. **Digest-addressed only** — a tag-addressed `PUT` is rejected (a mirror has no tag index to update). Requires `member`+. |
| `GET` | `/v2/{repo}/blobs/sha256:...` | yes | 307 to a presigned URL if the resolved store supports it, else proxied. |
| `POST` | `/v2/{repo}/blobs/uploads/` | — | Push init. Requires `member`+. |
| `PUT` | `/v2/{repo}/blobs/uploads/{uuid}?digest=...` | — | Push finalize, monolithic only. Requires `member`+. |

## Wire protocol — virtual registry (`Host` = a tenant's configured registry hostname)

Same route shapes as the mirror's OCI set, but there's no upstream to
defer to — every response is served straight from `enterprise/manifesttag`
/ storage, and tag-addressed push is accepted (a virtual registry *is*
the tag index's origin). Classic routes are new, not shared with any
other ecosystem.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/v2/` | Probe. |
| `GET`/`POST` | `/v2/token` | Same token exchange as the mirror. |
| `GET` | `/v2/{repo}/tags/list` | Served from `manifesttag.Store` directly. |
| `GET` | `/v2/{repo}/manifests/{ref}` | `ref` may be a tag (resolved via `manifesttag.Store.ResolveTag`) or a digest. 404 if unresolvable — no upstream fallback. |
| `PUT` | `/v2/{repo}/manifests/{ref}` | `ref` may be a **tag or a digest**. Verifies every blob digest the manifest references already exists, upserts the tag index if tag-addressed, and (async, tag-addressed only) syncs the classic catalog. Requires `member`+. |
| `GET` | `/v2/{repo}/blobs/sha256:...` | Presigned redirect or streamed, same as a mirror. |
| `POST` | `/v2/{repo}/blobs/uploads/` | Push init. Requires `member`+. |
| `PUT` | `/v2/{repo}/blobs/uploads/{uuid}?digest=...` | Push finalize, monolithic only. Requires `member`+. |
| `GET` | `/index.yaml` | Classic index, generated from `helmchart.Store` and cached 10s. HTTP Basic (password = token), not Bearer. |
| `GET` | `/charts/{name}/{version}.tgz` | Serves the URL `/index.yaml`'s entries point at. HTTP Basic. Presigned redirect or streamed. |

`{repo}` in the OCI routes is an arbitrary repository path (`charts`,
`team/mychart`, ...) chosen by whoever pushes — for a chart that only
ever arrived via the classic multipart upload, the synthesized OCI
`{repo}` defaults to the chart's own `name`.
