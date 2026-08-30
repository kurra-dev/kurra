# Maven — API reference

## Wire protocol

One route, `GET /maven/*path`, dispatched by filename:

| `path` shape | Cached? | Notes |
|---|---|---|
| ends in `maven-metadata.xml` or `maven-metadata.xml.*` (any depth) | no | Live-proxied version-listing metadata + its checksum siblings. |
| `{groupPath}/{artifactId}/{version}/{filename}` | yes | Cache-through; `400` if the path doesn't parse to at least 4 segments or contains `..`. |

## Admin API (shared, not Maven-specific)

`/api/v1/tenants/{tenantID}/credentials` with `{"ecosystem":"maven",
"scheme":"basic","username":"<settings.xml username>","secret":"<password
or token>"}` — see `internal/credential`. No Maven-specific admin routes.
