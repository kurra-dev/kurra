# RubyGems: API reference

Every route lives under a registry: `/rubygems/{slug}/...`. Auth on every
route: HTTP Basic (token as password, what Bundler sends) or the raw
`Authorization: <token>` header (what `gem push`/`gem yank` send). See auth.md.
Errors are plain-text bodies (the RubyGems convention), not the JSON error
envelope of the admin API. An unknown or removed slug is 404 `registry not
found`; a token without the permission for a write is 403.

## Reading

| Method | Path | Mirror | Hosted |
|---|---|---|---|
| GET | `/rubygems/{slug}/versions` | Live-proxied from the registry's upstream, with reserved and ever-hosted gems removed. | Built from the registry's gems: `created_at: <time>`, `---`, then `<gem> <v1,-v2,...> <md5 of the gem's info document>`; a `-` marks a yanked version. |
| GET | `/rubygems/{slug}/names` | Live-proxied, with reserved and ever-hosted gems removed. | `---` and one gem name per line. |
| GET | `/rubygems/{slug}/info/{name}` | Live-proxied; reputation-gated; 403 for a reserved or ever-hosted gem. | `---` then one line per non-yanked version, `<version>[-platform] <deps>\|checksum:<sha256>[,ruby:<req>]`. 404 for a gem the registry does not have, or one spelled in another letter case than its first push. |
| GET | `/rubygems/{slug}/gems/{filename}` | Cache-through `.gem`, verified against the info checksum and stored under the registry's prefix. 404 for a gem the upstream lacks or has yanked; 403 for a reserved or ever-hosted gem, also when cached. | The pushed `.gem`. 404 for a missing or yanked version; 502 if storage fails. |
| GET | `/rubygems/{slug}/specs.4.8.gz`, `latest_specs.4.8.gz`, `prerelease_specs.4.8.gz`, `quick/*`, `api/v1/dependencies[.json]` | 404 | 404 with a plain-text note that the registry serves Bundler only. |

Index documents of both kinds carry `ETag: "<md5 of the body served>"` and answer
`If-None-Match` with 304. A `Range` header is ignored (200 with the whole
document). A mirror's documents are the upstream's, except that denied gems are
removed from `versions` and `names`.

## Hosted writes

All three need the `rubygems:publish` permission. A mirror answers 405.
Only `gem push` also needs the hosted-registry entitlement; yank and unyank work
for a lapsed organization.

| Method | Path | Body / params | Success | Errors |
|---|---|---|---|---|
| POST | `/rubygems/{slug}/api/v1/gems` | raw `.gem` bytes (real `gem push --host`) | 200 `Successfully registered gem: <name> (<version>)` | 400 invalid gem, 403 not licensed, 409 `Repushing of gem versions is not allowed.` or the version was removed or is being pushed (`Retry-After`), 413 over `KURRA_RUBYGEMS_MAX_PUSH_BYTES`, 424 no storage bucket, 502 storage failure |
| DELETE | `/rubygems/{slug}/api/v1/gems/yank` | form params `gem_name`, `version`, optional `platform` | 200 `Successfully yanked gem: <name> (<version>)` | 400 missing params, 404 no such version |
| PUT | `/rubygems/{slug}/api/v1/gems/unyank` | same params | 200 `Successfully updated gem: ...` | same |

The unyank endpoint is documented and implemented, but current `gem` has no
un-yank command, so no real client drives it.

Yank params are read from the URL query and the form-encoded request body
(1 MiB at most); `gem yank` sends them in a DELETE body, which `net/http`
ignores, so the handler parses the body itself. The version is matched by its
canonical form (`1.0` yanks `1.0.0`) and the platform defaults to `ruby`.

## Admin API (shared, not RubyGems-specific)

Registries: `/api/v1/tenants/{tenantID}/registries` with
`{"ecosystem":"rubygems","kind":"hosted"|"mirror","slug":"..."}`. Outbound
credentials: `/api/v1/tenants/{tenantID}/credentials` with
`{"ecosystem":"rubygems","scheme":"raw","secret":"<token>"}`: see
`internal/credential`. No RubyGems-specific admin routes.
