# Docker / OCI — API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Role | Notes |
|---|---|---|---|
| `POST` | `/upstreams` | `member` | `{"name","hostname","upstream_host","ecosystem":"docker"}`. 409 on a hostname already claimed by any upstream or virtual Helm registry. Counts against `Tenant.MaxUpstreams` (shared with virtual Helm registries — see [docs/helm](../helm/api.md)). |
| `GET` | `/upstreams` | `read_only` | Lists both `docker`- and `helm`-labelled upstreams. |
| `DELETE` | `/upstreams/{upstreamID}` | `admin` | Drops the row and its hostname claim. Does not GC any cached blobs — a mirror's cache is just a cache. |
| `POST` | `/credentials` | `admin` | `{"ecosystem":"docker","upstream_id":"<oci_upstreams.id>","scheme","secret"}` — see `internal/credential`. `upstream_id` is required here, unlike the 7 fixed-upstream ecosystems, since a tenant can have more than one `"docker"` upstream. |
| `GET`/`DELETE` | `/credentials[/{id}]` | `read_only`/`admin` | Shared with every ecosystem. |

## Wire protocol (`Host` = a tenant's configured mirror hostname)

Identical route set to [Helm's mirror side](../helm/api.md#wire-protocol--mirror-host--a-tenants-configured-mirror-hostname):

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/v2/` | no | Reachability probe — answered by kurra itself once auth passes, never proxied upstream (see [auth.md](auth.md)). |
| `GET`/`POST` | `/v2/token` | — | Distribution-spec token exchange — see [auth.md](auth.md). |
| `GET` | `/v2/{repo}/tags/list` | no | Always live-proxied. |
| `GET` | `/v2/{repo}/manifests/{tag}` | no | Live-proxied; a tag can repoint upstream at any time. |
| `GET` | `/v2/{repo}/manifests/sha256:...` | yes | Cache-first through `cache.Gateway`; Docker Hub quota checked first if `Gateway.Quota` is configured. |
| `PUT` | `/v2/{repo}/manifests/sha256:...` | — | Push, digest-addressed only. Requires `member`+. |
| `GET` | `/v2/{repo}/blobs/sha256:...` | yes | 307 to a presigned URL if the resolved store supports it, else proxied. |
| `POST` | `/v2/{repo}/blobs/uploads/` | — | Push init. Requires `member`+. |
| `PUT` | `/v2/{repo}/blobs/uploads/{uuid}?digest=...` | — | Push finalize, monolithic only. Requires `member`+. |

`{repo}` is the full repository path (e.g. `library/alpine`,
`myorg/myimage`) — arbitrary depth, since repo names can contain slashes.
