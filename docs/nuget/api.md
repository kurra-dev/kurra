# NuGet — API reference

## Wire protocol

| Method | Path | Cached? | Notes |
|---|---|---|---|
| `GET` | `/nuget/v3/index.json` | no | v3 service index, `PackageBaseAddress/*` resource's `@id` rewritten to cachegate. |
| `GET` | `/nuget/v3-flatcontainer/{id}/index.json` | no | Version list; `id` lowercased. |
| `GET` | `/nuget/v3-flatcontainer/{id}/{version}/{filename}` | yes | Cache-through package content; `id` lowercased. |

## Admin API (shared, not NuGet-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"nuget",
"scheme":"bearer","secret":"<api key>"}` — see `internal/credential`. No
NuGet-specific admin routes.
