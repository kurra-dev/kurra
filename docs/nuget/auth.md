# NuGet: authentication and authorization

`withNugetAuth` (`nugetAuthToken`) accepts `Authorization: Bearer
<kurra-token>`, then HTTP Basic with the token as the password, and on
write methods `X-NuGet-ApiKey` (push). When an API key and Basic are both
sent they must be the same token. `dotnet`/`nuget` send credentials only
after a challenge, so a 401 carries `WWW-Authenticate: Basic`. No RBAC
beyond token validity: NuGet's fetch path is read-only.

## Outbound credential

A tenant can configure an outbound credential for the `nuget` ecosystem
so kurra's fetch to `api.nuget.org` is authenticated. Attached on the
cached package-content path and on both live-proxied routes (service
index, version list; `FetchMetadataLive`). If a configured credential
cannot be resolved, the fetch fails with 502 rather than falling back to
anonymous.
