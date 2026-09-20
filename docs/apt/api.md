# apt — API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Role | Notes |
|---|---|---|---|
| `POST` | `/apt-upstreams` | `member` | `{"name","slug","upstream_base"}`. `slug` must be a single URL path segment (letters, digits, `-`/`_`/`.`, no `/` or whitespace); 409 if already used by this tenant (unique per tenant, not global — unlike OCI's globally-claimed hostname). `upstream_base` must be an absolute http(s) URL with no embedded userinfo (422 otherwise — configure a credential separately instead, see below). Counts against `Tenant.MaxUpstreams`, counted independently of OCI/Helm's own upstream count. |
| `GET` | `/apt-upstreams` | `read_only` | Lists the tenant's own apt upstreams. |
| `DELETE` | `/apt-upstreams/{upstreamID}` | `admin` | Drops the row, then best-effort deletes any credential configured for it (`ecosystem:"apt"` + this `upstream_id`) — logged, not fatal, on a credential-store hiccup. Does not GC any cached content — a mirror's cache is just a cache. |
| `POST` | `/credentials` | `admin` | `{"ecosystem":"apt","upstream_id":"<apt_upstreams.id>","scheme","secret"}` — see `internal/credential`. `upstream_id` is required here, unlike the 7 fixed-upstream ecosystems, since a tenant can have more than one apt upstream — same posture as `docker`/`helm`. |
| `GET`/`DELETE` | `/credentials[/{id}]` | `read_only`/`admin` | Shared with every ecosystem. |

## Wire protocol

One route, `GET /apt/*path`, where `path` is `{upstream_slug}/{rest}` —
`rest` is an ordinary apt repository-relative path, dispatched internally
(same reason `cargoHandler`'s single route is: a catch-all can't share a
gin route-tree parent with a sibling).

| `rest` shape | Cached? | Notes |
|---|---|---|
| `dists/{suite}/{InRelease,Release,Release.gpg}` | no | Live-proxied, byte-for-byte, through `FetchMetadataLive`. The GPG trust root — never touched, never verified. |
| `dists/{suite}/{component}/binary-{arch}/Packages[.gz\|.xz]` | no | Live-proxied through `FetchMetadataLive`, ETag-conditional against upstream. |
| `dists/.../binary-{arch}/by-hash/{algo}/{hash}` | yes | Cache-through — content-addressed, so safe to cache even though it serves the same bytes as the logical `Packages` path above. |
| `pool/{component}/{a}/{pkg}/{pkg}_{version}_{arch}.deb` | yes | Cache-through; `Name`/`Version` parsed from the filename (`pkg_version_arch.deb` — Debian policy forbids `_` in either, so splitting on it is unambiguous) for catalog/search parity with npm/PyPI's own version-in-filename adapters. |

A 404 ("unknown apt upstream") is returned if `{upstream_slug}` doesn't
match one of the authenticated tenant's own configured rows —
`internal/aptupstream.Store.GetUpstreamBySlug`, scoped by tenant.
