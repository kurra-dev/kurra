# NuGet: API reference

## Wire protocol

Every route is under `/nuget/{slug}/`, where `{slug}` is the slug of one of the
tenant's NuGet registries. An unknown or removed slug is a 404, and so is every
unprefixed path. Errors are plain text. `HEAD` is answered wherever `GET` is.

| Method | Path | Registry | Notes |
|---|---|---|---|
| `GET` | `/nuget/{slug}/v3/index.json` | both | Service index. A mirror's `PackageBaseAddress/*` is rewritten to the registry and its publish and signature resources dropped; a hosted registry's is generated. |
| `GET` | `/nuget/{slug}/v3-flatcontainer/{id}/index.json` | both | Version list; `id` lowercased. Hosted: every ready version, listed or not, canonical and in NuGet order. |
| `GET` | `/nuget/{slug}/v3-flatcontainer/{id}/{version}/{filename}` | both | `.nupkg` (mirror: cache-through; hosted: from storage) or, hosted, `.nuspec` as pushed. |
| `GET` | `/nuget/{slug}/v3/registration/{id}/index.json` | hosted | Registration index, plain hive (no SemVer 2.0.0 packages). |
| `GET` | `/nuget/{slug}/v3/registration/{id}/page/{lower}/{upper}.json` | hosted | A registration page. |
| `GET` | `/nuget/{slug}/v3/registration/{id}/{version}.json` | hosted | A registration leaf. |
| `GET` | `/nuget/{slug}/v3/registration-semver2/{id}/...` | hosted | The same three documents in the SemVer 2.0.0 hive. |
| `GET` | `/nuget/{slug}/v3/search` | hosted | `q`, `skip`, `take`, `prerelease`, `semVerLevel`, `packageType`. |
| `GET` | `/nuget/{slug}/v3/autocomplete` | hosted | `q` or `id`, plus `skip`, `take`, `prerelease`, `semVerLevel`. |
| `PUT` | `/nuget/{slug}/v3/push` and `.../v3/push/` | hosted | `nuget push`: multipart, the first part is the `.nupkg`. `nuget:publish` and the hosted-registry license. 201, 400, 403, 409, 413, 422, 503. |
| `DELETE` | `/nuget/{slug}/v3/push/{id}/{version}` | hosted | `nuget delete`: unlist. `nuget:publish`. 204, 404. |
| `POST` | `/nuget/{slug}/v3/push/{id}/{version}` | hosted | Relist. `nuget:publish`. 200, 404. |

A mirror answers 404 to registration, search and autocomplete, and 405 to a
write. A hosted registry answers 404 for anything it does not have and never
reaches nuget.org.

## Admin API (shared, not NuGet-specific)

`/api/v1/tenants/{tenantID}/registries` creates, lists and removes registries
(`{"ecosystem":"nuget","kind":"hosted","slug":"main"}`; the slug is permanent).
`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"nuget",
"scheme":"bearer","secret":"<api key>"}` configures the outbound credential of
the mirror: see `internal/credential`. No NuGet-specific admin routes.
