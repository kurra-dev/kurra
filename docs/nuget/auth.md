# NuGet: authentication and authorization

`withNugetAuth` (`nugetAuthToken`) accepts `Authorization: Bearer
<kurra-token>`, then HTTP Basic with the token as the password, and on write
methods (`PUT`, `POST`, `DELETE`) `X-NuGet-ApiKey` (push). When an API key and
Basic are both sent they must be the same token, or the request is a 401.
`dotnet`/`nuget` send credentials only after a challenge, per URL, so a 401
carries `WWW-Authenticate: Basic realm="kurra"` and a client makes two requests
for each first one.

After authentication every request is resolved to the tenant's registry with the
slug in the path (`api.ResolveRegistry`): a registry of another tenant, an unknown
slug and a removed registry are all a 404. A push (`PUT`) needs the
`nuget:publish` permission (403 without it). Unlisting (`DELETE`) and relisting
(`POST` on the same path) need `nuget:delete` instead, which `nuget:publish` does
not imply; a read needs only a valid token. The permission is checked in the
write handlers rather than before them, so a refused attempt on a hosted
registry is audited with the id and version it named; on a mirror, where nothing
is audited, it still decides between 403 and 405 (`nuget:delete` for an unlist
or relist). A push also needs the hosted-registry license (403 with a plain-text
body saying so); unlisting, relisting and deprecation do not. The deprecation
admin route needs `nuget:publish`, on the tenant the token belongs to. Removing
a version through the admin API (`nuget-packages/remove`) needs `nuget:delete`.

## Outbound credential

A mirror registry may reference a shared upstream credential
(`upstream_credential_id`, an encrypted tenant-scoped object many mirrors can
use). It is attached to the service index, version list and registration fetches,
the package-content fetch and the search queries, but only when the request goes
to the service index's own origin (same scheme and host): a flat container,
registration or search service that the index places on another host (nuget.org's
search is on its own host) is fetched without it, and a redirect to another host
drops it. A reference that cannot be resolved (it does not exist, belongs to
another tenant, cannot be decrypted, or the instance has no credential store)
fails closed: every route is a `502` and nothing is sent upstream. A mirror with
no reference fetches anonymously, with no `Authorization` header at all; the
seeded nuget.org mirror needs none. An upstream `401` or `403` is a `502` to the
client, so it does not conclude that its own kurra token is bad.
