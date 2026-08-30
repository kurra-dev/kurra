# NuGet — authentication and authorization

`withNugetAuth` requires `Authorization: Bearer <cachegate-token>` — how
`dotnet`/`nuget` send an API key, per the code's own convention. **This is
the one ecosystem where confidence in the scheme is genuinely low** — no
real `dotnet`/`nuget` CLI was available to verify against, and the
standard `NuGet.Config` `packageSourceCredentials` mechanism sends HTTP
Basic by default. Only the `curl`-with-Bearer path has actually been
exercised against a running server; see `tests/nuget/README.md`. If a
real client's restore 401s, switching `withNugetAuth` to Basic (matching
the fix PyPI already went through) is the first thing to try. No RBAC
beyond token validity — NuGet's fetch path is read-only.

## Outbound credential

A tenant can configure an outbound credential for the `nuget` ecosystem
so cachegate's fetch to `api.nuget.org` is authenticated. Attached only
on the cached package-content path — both live-proxied routes (service
index, version list) are always anonymous, same gap as
[npm](../npm/auth.md)/[PyPI](../pypi/auth.md).
