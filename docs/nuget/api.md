# NuGet: API reference

## Wire protocol

Every route is under `/nuget/{slug}/`, where `{slug}` is the slug of one of the
tenant's NuGet registries. An unknown or removed slug is a 404, and so is every
unprefixed path. Errors are plain text. `HEAD` is answered wherever `GET` is.

| Method | Path | Registry | Notes |
|---|---|---|---|
| `GET` | `/nuget/{slug}/v3/index.json` | both | Service index. A mirror lists what its upstream's index offers that kurra serves (flat container, registration, search, autocomplete) under the registry's prefix and leaves out publish, signature, catalog and vulnerability resources; a hosted registry's is generated. |
| `GET` | `/nuget/{slug}/v3-flatcontainer/{id}/index.json` | both | Version list; `id` lowercased. Mirror: the upstream's, live, served stale when it is down. Hosted: every ready version, listed or not, canonical and in NuGet order. |
| `GET` | `/nuget/{slug}/v3-flatcontainer/{id}/{version}/{filename}` | both | `.nupkg` or `.nuspec` (mirror: cache-through, the file name must be `{id}.{version}.nupkg` or `{id}.nuspec`; hosted: from storage, `.nuspec` as pushed). A `.nupkg` `GET` is `307` to a presigned storage URL when the registry's delivery mode is `redirect`, the package is at least `KURRA_REDIRECT_MIN_BYTES` and the store can presign; otherwise streamed. `.nuspec` and `HEAD` are always streamed. |
| `GET` | `/nuget/{slug}/v3/registration/{id}/index.json` | both | Registration index, plain hive (no SemVer 2.0.0 packages). A mirror serves its upstream's, rewritten to the registry. |
| `GET` | `/nuget/{slug}/v3/registration/{id}/page/{lower}/{upper}.json` | both | A registration page. |
| `GET` | `/nuget/{slug}/v3/registration/{id}/{version}.json` | both | A registration leaf. |
| `GET` | `/nuget/{slug}/v3/registration-semver2/{id}/...` | both | The same three documents in the SemVer 2.0.0 hive. |
| `GET` | `/nuget/{slug}/v3/search` | both | `q`, `skip`, `take`, `prerelease`, `semVerLevel`, `packageType`. A mirror forwards only these, 400 for a bad `skip`, `take` or `prerelease`. |
| `GET` | `/nuget/{slug}/v3/autocomplete` | both | `q` or `id`, plus `skip`, `take`, `prerelease`, `semVerLevel`. |
| `PUT` | `/nuget/{slug}/v3/push` and `.../v3/push/` | hosted | `nuget push`: multipart, the first part is the `.nupkg`. `nuget:publish` and the hosted-registry license. 201, 400, 403 (also strict mode with no covering reservation, or an id a mirror of the tenant already serves and no override exists: never a 409, which `--skip-duplicate` reads as success), 409 (version already pushed), 413, 422, 501 (symbol package), 503. |
| `DELETE` | `/nuget/{slug}/v3/push/{id}/{version}` | hosted | `nuget delete`: unlist, a flag. `nuget:delete`. 204, 403, 404. |
| `POST` | `/nuget/{slug}/v3/push/{id}/{version}` | hosted | Relist. `nuget:delete`. 200, 403, 404. |

A hosted registry's documents carry `Cache-Control: private, no-cache` and a
strong `ETag` (the version list and registration also `Last-Modified`), and
answer `If-None-Match` and `If-Modified-Since` with 304; a `.nupkg` also answers
`Range` and `If-Range` with 206. Any write method on a document route is a 405
with `Allow`, audited on a hosted registry. The 401 of every route carries
`WWW-Authenticate: Basic realm="kurra"`; credentials are a Bearer token, the Basic
password, or `X-NuGet-ApiKey` on a write.

A mirror answers 405 to a write. It answers 404 to a registration hive, search
or autocomplete that its upstream's service index does not offer, to a package
the upstream does not have, and to an id reserved by a hosted registry of the
organization or ever published to one of the tenant (NuGet clients fail a
restore on any other status for a source that "does not have" a package). It
answers 502 when its upstream, or the credential it needs, is unavailable, and
when the upstream's service index or a registration document is not one. A
hosted registry answers 404 for anything it does not have and never reaches an
upstream.

## Admin API (shared, not NuGet-specific)

`/api/v1/tenants/{tenantID}/registries` creates, lists and removes registries
(`{"ecosystem":"nuget","kind":"hosted","slug":"main"}`; the slug is permanent).
A mirror's `upstream_url` is the URL of the upstream's service index, for example
`https://api.nuget.org/v3/index.json`, and its `upstream_credential_id`
references a shared upstream credential (see [auth.md](auth.md)).

| Method | Path | Notes |
|---|---|---|
| `PUT` | `/api/v1/tenants/{tenantID}/registries/{registryID}/nuget-packages/{id}/versions/{version}/deprecation` | Deprecate a version of a hosted registry. Body `{"reasons": ["Legacy" \| "CriticalBugs" \| "Other"], "message": "...", "alternate_package": {"id": "...", "range": "..."}}`. `nuget:publish`; not license-gated; audited. 200 with the version's deprecation; 400, 403, 404, 409 (a mirror). A flag: the version stays listed and downloadable. |
| `DELETE` | same path | Clear the deprecation. 200 also when there was none. |
| `POST` | `/api/v1/tenants/{tenantID}/registries/{registryID}/nuget-packages/remove` | Remove one version (listed or not) or, with no `version`, every published version of a package: `404` on every route at once, tombstoned for good. Body `{"package": "Acme.Widgets", "version": "1.0", "reason": "..."}`. `nuget:delete`; not license-gated; audited. 200 `{"package", "state", "versions"}`; 400, 403, 404, 409 (a mirror), 422. The `.nupkg` is kept until purged. |
| `POST` | `.../nuget-packages/restore` | Bring a removed version back within the registry's `retention_days` and clear its tombstone. Body as above, `version` required. `registries:admin`. 409 when the version is not removed, past retention or purged. |
| `POST` | `.../nuget-packages/purge` | Delete the `.nupkg` of a removed version (every removed version when no `version`); a permanent purged tombstone stays. `registries:hard_delete`; repeatable; allowed on a removed registry. 409 while a version is still published. |

`id` and `version` are matched as NuGet matches them (any case, any spelling of
the version), and the response names the canonical form.

## Namespace admin API

Under `/api/v1/tenants/{tenant_id}`, all needing `registries:admin` (shared with
the other ecosystems; see the swagger for the full schemas and the README's
[Namespace and trust](README.md#namespace-and-trust) for the rules). Reservations
are id prefixes of whole dot-separated segments, compared case-insensitively
(`Acme` covers `Acme` and `Acme.*`; a trailing `.*` is accepted).

| Method | Path | What it does |
|---|---|---|
| `POST` | `/registries/{registry_id}/reservations` | Reserves an id prefix. `409` when it overlaps an existing reservation of the organisation or covers a package another hosted registry of the tenant holds (of any tenant, for an organization-wide reservation); `422` for an invalid prefix, or for `shadow_public_override` (which needs an exact name). The `201` body carries a `public_prefix` warning, since a prefix is not checked against the mirrors' upstreams. Needs the license. |
| `PATCH` | `/registries/{registry_id}` | `{"strict_mode": false}` turns strict mode off or on. Needs the license. |
| `PUT` | `/shadow-overrides` | `{"ecosystem": "nuget", "name": "Newtonsoft.Json"}`: records the override for the exact id (who and when), idempotent. Needs the license. |
| `GET` | `/shadow-overrides?ecosystem=nuget` | Lists the tenant's overrides. |
| `DELETE` | `/shadow-overrides?ecosystem=nuget&name=newtonsoft.json` | Removes one; `404` if there is none. |
| `GET` | `/ever-hosted?ecosystem=nuget` | Lists the ids ever pushed (lowercase). |
| `DELETE` | `/ever-hosted?ecosystem=nuget&name=acme.core[&confirm=true]` | Releases an id: `204` when every version is purged (or with `confirm=true`), `409` otherwise. Works under a lapsed license. |
