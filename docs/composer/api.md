# Composer: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries/{registryID}/composer-packages` | `composer_packages:write` | Needs the hosted-registry license. Multipart form: `version` (e.g. `1.2.3`, `dev-main`) and `zip` (package source with `composer.json` at the root or exactly one directory deep). 201 `{"ok":true,"name","version"}`. |

Registries themselves (create, list, remove) are the shared registries API
(`/registries`), with `"ecosystem":"composer"` and a `kind` of `mirror` or
`hosted`.

The earlier tenant upstream routes remain, but nothing serves them:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/composer-upstreams` | `upstreams:write` | `{"name","slug","upstream_base","kind"}`. `kind` is `"mirror"` (default); `"published"` is refused with 422, hosted packages belong to a hosted registry. |
| `GET` | `/composer-upstreams` | `upstreams:read` | Lists the tenant's rows. |
| `DELETE` | `/composer-upstreams/{upstreamID}` | `upstreams:write` | Drops the row. |

Upload errors (all in the standard error envelope, see `contributing/api.md`):

| Status | Code | When |
|---|---|---|
| 400 | `bad_request` | missing `version` or `zip`; a version that is not a Composer version; a body that is not multipart; a zip that is unreadable or has no `composer.json` in reach; `composer.json` that is not a JSON object, is over 1 MiB, or has a missing or invalid `name`; a `version` in `composer.json` that differs from the upload's |
| 403 | `forbidden` | the organization is not licensed for hosted registries, or the tenant in the path is not the caller's |
| 404 | `not_found` | the registry does not exist, belongs to another tenant or is removed |
| 409 | `conflict` | the version, or another spelling of it, is already published or was removed; another upload of it is in progress (with `Retry-After`); the upload took too long and was abandoned; or the registry is a mirror |
| 413 | `bad_request` | the zip, or the form around it, is over its limit |
| 424 | `conflict` | the tenant has no storage bucket configured |

## Wire protocol

Routes under `/composer/{slug}/`, authenticated with HTTP Basic (the password is
the token) and resolved to the tenant's Composer registry with that slug before
anything else; errors are plain text. An unknown or removed slug is a 404; a
`..` anywhere in the path is a 400.

Hosted registries (`kind: "hosted"`), `GET` only; a shape not listed is a 404:

| Path | Notes |
|---|---|
| `packages.json` | `{"packages":{},"metadata-url":"<base>/composer/{slug}/p2/%package%.json"}`. |
| `p2/{vendor}/{package}.json` | The tagged versions, built from database rows on each read; 404 if the package is unknown or has none. |
| `p2/{vendor}/{package}~dev.json` | The branch versions; 404 if it has none. |
| `files/{vendor}/{package}/{version}.zip` | The stored zip, `Content-Type: application/zip`; 404 if the version is unknown, 502 if storage fails. |

Mirrors (`kind: "mirror"`):

| Path | Cached? | Notes |
|---|---|---|
| `packages.json` | last good copy only | Live-proxied, served stale when the upstream is down; `metadata-url` and the advisory `api-url` set to the registry's routes, v1 provider fields, `mirrors` and `notify-batch` removed. |
| `p2/{vendor}/{package}.json`, `p2/{vendor}/{package}~dev.json` | last good copy only | Live-proxied, served stale when the upstream is down; every `dist.url` rewritten to a `dists/` or `dist/` route, per-dist `mirrors` removed. 404 for an unknown package, 502 for any other upstream failure (a 401 or 403 from the upstream included), 403 for a reserved name. |
| `dists/{vendor}/{package}/{reference}.{type}` | yes | Cache-through under the registry's prefix. On a miss the upstream's `p2` documents name the URL for that reference. 404 for an unknown reference or type, 403 for a reserved name, 503 with `Retry-After` when the dist host rate-limits. |
| `dist/{vendor}/{package}/{token}` | yes | The form for a dist with no usable reference. The token is valid for that registry, package and tenant only: 401 for an invalid or expired token, 403 if minted for a different tenant. |
| `api/security-advisories` (`GET` or `POST`, form `packages[]`) | no | Names the tenant hosts, an organization reservation covers or the tenant has ever hosted are dropped, the rest forwarded to the upstream's advisory API. Needs only the read permission. |

A mirror has no hosted routes, and a hosted registry has no `dists/`, `dist/` or
advisory route. A reserved name is a plain-text `403` that does not say which
registry holds it, a failed reservation lookup a `502`.

Every generated URL is built on `KURRA_BASE_URL` and the registry's prefix.
