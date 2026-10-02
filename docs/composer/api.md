# Composer: API reference

## Admin API

Under `/api/v1/tenants/{tenantID}`, `withAdminAuth` (Bearer) + RBAC:

| Method | Path | Permission | Notes |
|---|---|---|---|
| `POST` | `/composer-upstreams` | `upstreams:write` | `{"name","slug","upstream_base","kind"}`. `slug` must be a single URL path segment (letters, digits, `-`/`_`/`.`, max 200, no `/` or whitespace); 409 if already used by this tenant (unique per tenant, not global). `upstream_base` must be an absolute http(s) URL with no embedded userinfo and a host that passes the private-network check (422 otherwise). `kind` is `"mirror"` (default when omitted) or `"published"` (422 for anything else); a `published` row still needs a valid `upstream_base`, which is stored but never read. Counts against `Tenant.MaxUpstreams`, independent of OCI/Helm/apt (403 `quota_exceeded`). |
| `GET` | `/composer-upstreams` | `upstreams:read` | Lists the tenant's own Composer upstreams (cursor-paginated), each with `id`, `tenant_id`, `name`, `slug`, `upstream_base`, `kind`, `created_at`. |
| `DELETE` | `/composer-upstreams/{upstreamID}` | `upstreams:write` | Drops the row, then best-effort deletes any credential configured for it (`ecosystem:"composer"` + this `upstream_id`): logged, not fatal. For a `published` row, its stored packages and versions cascade-delete with it (real FK). Does not GC cached mirror content. |
| `POST` | `/credentials` | `credentials:write` | `{"ecosystem":"composer","upstream_id":"<composer_upstreams.id>","scheme","secret"}`: see `internal/credential`. `upstream_id` is required, as for `docker`/`helm`/`apt`. |
| `GET`/`DELETE` | `/credentials[/{id}]` | | Shared with every ecosystem. |
| `POST` | `/composer-upstreams/{upstreamID}/packages` | `composer_packages:write` | Needs the hosted-registry license. Multipart form: `version` (e.g. `1.2.3`) and `zip` (package source with `composer.json` at the root or exactly one directory deep). 201 `{"ok":true}`. |

Publish upload errors (all in the standard error envelope, see
`contributing/api.md`):

| Status | Code | When |
|---|---|---|
| 400 | `bad_request` | missing `version`/`zip`; zip unreadable or has no `composer.json`; `composer.json` `name` missing or not a valid `vendor/name` |
| 403 | `forbidden` | the organization is not licensed for hosted registries |
| 409 | `conflict` | that `(package, version)` is already published |
| 422 | `validation_error` | `upstreamID` is not one of this tenant's Composer upstreams, or its `kind` is not `published` |

## Wire protocol

One route, `GET /composer/*path`, where `path` is `{upstream_slug}/{rest}`.

Mirror upstreams (`kind: "mirror"`):

| `rest` shape | Cached? | Notes |
|---|---|---|
| `packages.json` | no | Live-proxied through `FetchMetadataLive`; `metadata-url` set to kurra's `p2` route, v1 provider fields removed. |
| `p2/{vendor}/{package}.json`, `p2/{vendor}/{package}~dev.json` | no | Live-proxied; every `dist.url` rewritten to `dist/{token}`. Non-200 upstream responses are relayed as-is. |
| `dist/{token}` | yes | Cache-through. Dispatched **before** any slug lookup: the token alone identifies what to fetch. 401 for an invalid/expired token, 403 if minted for a different tenant. |

Published upstreams (`kind: "published"`): every `rest` goes to
`ComposerHosted.ServePath`; a shape it does not recognize is a 404. Reads
are never license-gated, so a lapsed organization keeps serving what it
published.

| `rest` shape | Cached? | Notes |
|---|---|---|
| `packages.json` | no | `{"packages":{},"metadata-url":".../composer/{slug}/p2/%package%.json"}`. |
| `p2/{vendor}/{package}[~dev].json` | no | Built from DB rows on each read; 404 if the package is unknown. |
| `files/{vendor}/{package}/{version}.zip` | stored blob | Read via `Gateway.GetDirect`; 404 if the version is unknown. |

A 404 ("unknown composer upstream") is returned if `{upstream_slug}`
doesn't match one of the authenticated tenant's own configured rows.
`..` anywhere in the path, or a path without both a slug and a rest, is a
400.
