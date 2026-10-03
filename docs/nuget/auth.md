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
slug and a removed registry are all a 404. A write (`PUT`, `POST`, `DELETE`)
needs the `nuget:publish` permission (403 without it); a read needs only a valid
token. A push also needs the hosted-registry license (403 with a plain-text body
saying so); unlisting and relisting do not.

## Outbound credential

A tenant can configure an outbound credential for the `nuget` ecosystem so
kurra's fetch to `api.nuget.org` is authenticated. Attached on the cached
package-content path and on both live-proxied routes of a mirror (service index,
version list; `FetchMetadataLive`). If a configured credential cannot be
resolved, the fetch fails with 502 rather than falling back to anonymous.
