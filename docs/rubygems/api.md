# RubyGems: API reference

Every route lives under a registry: `/rubygems/{slug}/...`. Auth on every
route: HTTP Basic (token as the password or, with no password, as the user
name; what Bundler sends), the raw `Authorization: <token>` header (what `gem
push`/`gem yank` send) or `Authorization: Bearer <token>`. A 401 carries
`WWW-Authenticate: Basic realm="kurra"`. See auth.md.
Errors are plain-text bodies (the RubyGems convention), not the JSON error
envelope of the admin API. An unknown or removed slug is 404 `registry not
found`; a token without the permission for a write is 403.

## Reading

| Method | Path | Mirror | Hosted |
|---|---|---|---|
| GET, HEAD | `/rubygems/{slug}/versions` | Live-proxied from the registry's upstream, with reserved and ever-hosted gems removed. | Built from the registry's gems: `created_at: <time>`, `---`, then `<gem> <v1,-v2,...> <md5 of the gem's info document>`; a `-` marks a removed (yanked) version. |
| GET, HEAD | `/rubygems/{slug}/names` | Live-proxied, with reserved and ever-hosted gems removed. | `---` and one gem name per line. |
| GET, HEAD | `/rubygems/{slug}/info/{name}` | Live-proxied; reputation-gated; 403 for a reserved or ever-hosted gem. | `---` then one line per ready version, `<version>[-platform] <deps>\|checksum:<sha256>[,ruby:<req>],created_at:<time>`. 404 for a gem the registry never had, or one spelled in another letter case than its first push; an empty document for a gem all of whose versions were removed. |
| GET, HEAD | `/rubygems/{slug}/gems/{filename}` | Cache-through `.gem`, verified against the info checksum and stored under the registry's prefix. 404 for a gem the upstream lacks or has yanked; 403 for a reserved or ever-hosted gem, also when cached. HEAD is 405. | The pushed `.gem`, with `ETag` (its sha256), `Last-Modified`, `Accept-Ranges`; 304, 206 and 416 as for any file. 404 for a missing or removed version; 502 if storage fails. |
| GET, HEAD | `/rubygems/{slug}/specs.4.8.gz`, `latest_specs.4.8.gz`, `prerelease_specs.4.8.gz`, `quick/*`, `api/v1/dependencies[.json]` | 404 | 404 with a plain-text note that the registry serves Bundler only, or that it has no gems yet. |

A `.gem` `GET` on either kind is `307` to a presigned storage URL when the
registry's delivery mode is `redirect`, the gem is at least
`KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise it is streamed.
`HEAD` and the compact index documents are always streamed. See
[README.md](README.md#delivery-mode).

Index documents of both kinds carry `ETag: "<md5 of the body served>"`, a
`Repr-Digest: sha-256=:<base64>:` of the whole body, `Accept-Ranges: bytes` and
`Cache-Control: private, no-cache`. A matching `If-None-Match` is a 304, a `Range`
is a 206 with `Content-Range` and the validators of the whole document (416 past
the end; `If-Range` is honoured) and HEAD answers the headers. A mirror's
documents are the upstream's, except that denied gems are removed from `versions`
and `names`; its validators are computed from the bytes it serves. See [the
compact index
protocol](https://guides.rubygems.org/rubygems-org-compact-index-api/).

## Hosted writes

Every write needs the `rubygems:publish` permission, except `gem yank`, which
needs `rubygems:delete` (`rubygems:publish` does not imply it). The handler
checks it (403 `this token lacks the rubygems:publish permission`, or
`rubygems:delete` for a yank), so a refused attempt is audited. A mirror
answers 405 (403 first for a token without the permission the request needs).
Only `gem push` also needs the hosted-registry entitlement; yank works for a
lapsed organization.

| Method | Path | Body / params | Success | Errors |
|---|---|---|---|---|
| POST | `/rubygems/{slug}/api/v1/gems` | raw `.gem` bytes (real `gem push --host`) | 200 `Successfully registered gem: <name> (<version>)` | 400 invalid gem, 403 not licensed or strict mode is on and no reservation covers the name, 409 `Repushing of gem versions is not allowed.`, or the version was removed or is being pushed (`Retry-After`), or the version would download under a file name (`<name>-<version>[-<platform>].gem`) another version of the registry already uses, or a mirror of the tenant already serves the gem and no override exists (the message names the mirror), 413 over `KURRA_RUBYGEMS_MAX_PUSH_BYTES`, 424 no storage bucket, 502 storage failure |
| DELETE | `/rubygems/{slug}/api/v1/gems/yank` | form params `gem_name`, `version`, optional `platform` | 200 `Successfully yanked gem: <name> (<version>)` | 400 missing params, 404 no such gem or version, 422 `The version <v> has already been yanked.` |
| POST, DELETE | `/rubygems/{slug}/api/v1/gems/{name}/owners` | `gem owner --add` / `--remove` | none | 501, nothing changed |
| GET | `/rubygems/{slug}/api/v1/gems/{name}/owners.yaml`, `owners.json` | `gem owner --list` | none | 404 unknown gem, 501 otherwise |
| GET, POST | `/rubygems/{slug}/api/v1/api_key` | `gem signin` key requests | none | 501 (API keys are kurra tokens) |

Yank is a removal, as on rubygems.org (see
[the docs](https://guides.rubygems.org/removing-a-published-gem/)): the version
is gone at once and can never be pushed again, and there is no unyank route.
Yank params are read from the URL query and the form-encoded request body
(1 MiB at most); `gem yank` sends them in a DELETE body, which `net/http`
ignores, so the handler parses the body itself. The version is matched by its
canonical form (`1.0` yanks `1.0.0`) and the platform defaults to `ruby`.

Each write, and each refused attempt, records an audit event with the gem and
version it named (`hosted.publish`, `hosted.delete`, `hosted.refused`).

## Admin API

Registries: `/api/v1/tenants/{tenantID}/registries` with
`{"ecosystem":"rubygems","kind":"hosted"|"mirror","slug":"..."}`. Outbound
credentials: a shared upstream credential,
`/api/v1/tenants/{tenantID}/upstream-credentials` with
`{"name":"...","scheme":"raw","secret":"<token>","allowed_upstreams":["<mirror upstream url>"]}`, that a mirror references by
`upstream_credential_id`: see `internal/upstreamcred`. Purging a removed registry deletes its gem rows and its
content under the registry's storage prefix; the tombstones stay.

Removing, restoring and purging hosted content are admin routes under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}` (gem
name in any letter case, version in any spelling of the release, a
platform-specific gem with the `platform` query parameter, `ruby` when omitted).
None is license-gated.

| Request | Permission | Notes |
|---|---|---|
| `DELETE .../{name}/{version}` | `rubygems:delete` | Removes one published version, as `gem yank` does; 200 `{name, state, versions}`. 404 for an unknown registry, gem, platform or published version; 409 for a mirror. |
| `DELETE .../{name}` | `rubygems:delete` | Removes every published version of the gem, on every platform. |
| `POST .../{name}/{version}/restore` | `registries:admin` | Within the registry's `retention_days`; 409 when the version is not removed, past retention, or purged. |
| `POST .../{name}/{version}/purge` | `registries:hard_delete` | Deletes the content of a removed version and keeps a permanent tombstone; repeatable; 409 for a published version. |
| `POST .../{name}/purge` | `registries:hard_delete` | Purges every removed version of the gem; 409 while one is still published. |

See the [README](README.md#removal) for the semantics.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). Gem names
compare case-insensitively; `-` and `_` are different characters.

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves an exact gem name or a glob (`acme-*`). `409` when it overlaps an existing reservation of the organisation, covers a gem another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation), or is an exact name a mirror's upstream serves (unless `shadow_public_override: true`). The `201` body may carry `warnings`. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "rubygems", "name": "rake"}`: records the override (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=rubygems` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=rubygems&name=rake` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=rubygems` | Lists the gem names ever pushed. |
| `DELETE` | `/ever-hosted?ecosystem=rubygems&name=rake[&confirm=true]` | Releases a name: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |
