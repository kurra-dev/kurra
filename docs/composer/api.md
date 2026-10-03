# Composer: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/registries/{registryID}/composer-packages` | `composer_packages:write` | Needs the hosted-registry license. Multipart form: `version` (e.g. `1.2.3`, `dev-main`) and `zip` (package source with `composer.json` at the root or exactly one directory deep). 201 `{"ok":true,"name","version","reference"}`; `reference` is the upload's dist reference. A release is written once; a dev version uploaded again replaces the earlier upload, which stays downloadable by its reference for the registry's retention window. Every attempt is audited, refused ones included. |
| `PUT` | `/registries/{registryID}/composer-packages/{vendor}/{name}/abandoned` | `composer_packages:write` | Sets Composer's abandoned flag. Optional JSON body `{"replacement":"vendor/other"}`. 200 `{"name","abandoned","replacement"}`. Not gated on the license; changing nothing when the flag is already so; audited. 404 for an unknown package, 400 for a replacement that is not a package name. |
| `DELETE` | `/registries/{registryID}/composer-packages/{vendor}/{name}/abandoned` | `composer_packages:write` | Clears the flag and its replacement. Same rules. |
| `POST` | `/registries/{registryID}/composer-packages/remove` | `registries:admin` | JSON `{"package":"vendor/name","version":"1.0.0","reason":"..."}`; an empty `version` removes every published version. 200 `{"package","state":"removed","versions":[...]}`. Soft delete: 404 on every route at once, a release is tombstoned under its normalized version, a dev version is not. Not license-gated; audited. 404 when the package or a published version is unknown. |
| `POST` | `/registries/{registryID}/composer-packages/restore` | `registries:admin` | JSON `{"package","version"}` (version required). 200 with `state` `ready`. 409 when not removed, past `retention_days`, purged, or a dev version uploaded again since. Not license-gated; audited. |
| `POST` | `/registries/{registryID}/composer-packages/purge` | `registries:hard_delete` | JSON `{"package","version"}`; an empty `version` purges every removed version. 200 with `state` `purged`. Deletes zips no other row references, keeps a permanent purged tombstone, is repeatable, 409 while a version is still published. Not license-gated; allowed on a removed registry; audited. |

The three routes above take the validation errors of the admin API: 400 for a
body that is not JSON, 422 for a package that is not lowercase `vendor/name` or a
version that is not a Composer version.

Registries themselves (create, list, remove) are the shared registries API
(`/registries`), with `"ecosystem":"composer"` and a `kind` of `mirror` or
`hosted`.

The earlier tenant upstream routes remain, but nothing serves them:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/composer-upstreams` | `upstreams:write` | `{"name","slug","upstream_base","kind"}`. `kind` is `"mirror"` (default); `"published"` is refused with 422, hosted packages belong to a hosted registry. |
| `GET` | `/composer-upstreams` | `upstreams:read` | Lists the tenant's rows. |
| `DELETE` | `/composer-upstreams/{upstreamID}` | `upstreams:write` | Drops the row. |

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). A Composer
reservation is a vendor, compared case-insensitively.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves a vendor (`acme`). `409` when it overlaps an existing reservation of the organisation or covers a package another hosted registry holds; `422` for a glob, a package name or `shadow_public_override`. A vendor is never probed: the `201` body carries a `guardrail.public_prefix` warning. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "composer", "name": "vendor/name"}`: records the override (who and when), idempotent. `422` for a name that is not `vendor/name`. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=composer` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=composer&name=vendor/name` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=composer` | Lists the package names ever uploaded. |
| `DELETE` | `/ever-hosted?ecosystem=composer&name=vendor/name[&confirm=true]` | Releases a name: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |

Upload errors (all in the standard error envelope, see `contributing/api.md`):

| Status | Code | When |
|---|---|---|
| 400 | `bad_request` | missing `version` or `zip`; a version that is not a Composer version; a body that is not multipart; a zip that is unreadable or has no `composer.json` in reach; `composer.json` that is not a JSON object, is over 1 MiB, or has a missing or invalid `name`; a `version` in `composer.json` that differs from the upload's |
| 403 | `forbidden` | the token lacks `composer_packages:write`, the organization is not licensed for hosted registries, the tenant in the path is not the caller's, or strict mode is on and no reservation of the registry covers the package's vendor |
| 404 | `not_found` | the registry does not exist, belongs to another tenant or is removed |
| 409 | `conflict` | the release, or another spelling of it, is already published or was removed; another upload of the same version is in progress (with `Retry-After`); the upload took too long and was abandoned; the registry is a mirror; or a mirror of the tenant already serves the package and no override exists (the message names the mirror) |
| 413 | `bad_request` | the zip, or the form around it, is over its limit |
| 424 | `conflict` | the tenant has no storage bucket configured |

## Wire protocol

Routes under `/composer/{slug}/`, authenticated with HTTP Basic (the password is
the token) or a bearer token and resolved to the tenant's Composer registry with
that slug before anything else; errors are plain text. A 401 carries
`WWW-Authenticate: Basic realm="kurra"`. An unknown or removed slug is a 404; a
`..` anywhere in the path is a 400. A write method (`POST` outside a mirror's
advisory route, `PUT`, `PATCH`, `DELETE`) is a 405 with `Allow`, changing
nothing; on a hosted registry it is audited as an unsupported operation.

Hosted registries (`kind: "hosted"`), `GET` and `HEAD`; a shape not listed is a
404. Every document and zip has `Cache-Control: private, no-cache`, an `ETag` and
`Last-Modified`, and answers `If-None-Match` and `If-Modified-Since` with a 304:

| Path | Notes |
|---|---|
| `packages.json` | `{"packages":{},"metadata-url":"<base>/composer/{slug}/p2/%package%.json","available-packages":[...],"list":"<base>/composer/{slug}/packages/list.json"}`. `available-packages` lists every package with a row, an all-removed one included. |
| `packages/list.json` | `{"packageNames":[...]}`; `?filter=` narrows by a `*` pattern. |
| `p2/{vendor}/{package}.json` | The tagged versions, newest first, built from database rows; an empty list when every version was removed; 404 if the package never existed. Each entry has `dist.reference` and `dist.shasum`, a package-level `time`, and `abandoned` when the flag is set. |
| `p2/{vendor}/{package}~dev.json` | The branch versions; 404 if it has none. |
| `files/{vendor}/{package}/{version}/{reference}.zip` | The stored zip of that upload, `Content-Type: application/zip`, `ETag` the zip's sha256, `Accept-Ranges: bytes`, `Range` and `If-Range` served; 404 if the version or reference is unknown or a superseded upload is past its retention window, 502 if storage fails. |

Mirrors (`kind: "mirror"`):

| Path | Cached? | Notes |
|---|---|---|
| `packages.json` | last good copy only | Live-proxied, served stale when the upstream is down; `metadata-url` and the advisory `api-url` set to the registry's routes, v1 provider fields, `mirrors`, `notify-batch`, `list`, `search`, `providers-api` and `metadata-changes-url` removed. An `ETag` derived from the rewritten bytes answers `If-None-Match` with a 304. |
| `p2/{vendor}/{package}.json`, `p2/{vendor}/{package}~dev.json` | last good copy only | Same `ETag`. Live-proxied, served stale when the upstream is down; every `dist.url` rewritten to a `dists/` or `dist/` route, per-dist `mirrors` removed. 404 for an unknown package, 502 for any other upstream failure (a 401 or 403 from the upstream included), 403 for a reserved name. |
| `dists/{vendor}/{package}/{reference}.{type}` | yes | Cache-through under the registry's prefix. On a miss the upstream's `p2` documents name the URL for that reference. 404 for an unknown reference or type, 403 for a reserved name, 503 with `Retry-After` when the dist host rate-limits. |
| `dist/{vendor}/{package}/{token}` | yes | The form for a dist with no usable reference. The token is valid for that registry, package and tenant only: 401 for an invalid or expired token, 403 if minted for a different tenant. |
| `api/security-advisories` (`GET` or `POST`, form `packages[]`) | no | Names the tenant hosts, an organization reservation covers or the tenant has ever hosted are dropped, the rest forwarded to the upstream's advisory API. Needs only the read permission. |

A mirror has no hosted routes, and a hosted registry has no `dists/`, `dist/` or
advisory route. A reserved name is a plain-text `403` that does not say which
registry holds it, a failed reservation lookup a `502`.

Every generated URL is built on `KURRA_BASE_URL` and the registry's prefix.
