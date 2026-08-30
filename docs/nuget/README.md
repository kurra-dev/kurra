# NuGet

A pull-through cache in front of NuGet's v3 protocol (`api.nuget.org`):
the service index, the flat-container version list, and flat-container
package content. `internal/registry/nuget` fetches `.nupkg` content;
`internal/api/nuget.go` owns the protocol — three routes instead of
one/two, because NuGet's v3 protocol itself is three documents.

`GET /nuget/v3/index.json` live-proxies the service index, rewriting only
the `PackageBaseAddress/*` resource's `@id` to cachegate's own
flat-container route (every other resource — search, autocomplete,
publish — is left pointing at the real service; cachegate doesn't
implement them). `GET /nuget/v3-flatcontainer/{id}/index.json`
live-proxies the version list (mutable). `GET /nuget/v3-flatcontainer/
{id}/{version}/{filename}` is cache-through — NuGet requires the `id`
segment lowercase, so cachegate lowercases it the same way real
flat-container URLs do before using it as both the upstream path and the
cache key.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Service-index live-proxy with `PackageBaseAddress` rewriting, version-
  list live-proxy, cache-through package-content fetch — same
  coalescing/fetch-mode/credential support as every fixed-upstream
  ecosystem.
- Bearer-token inbound auth.

## Missing features / known gaps

- **Auth scheme is unverified and plausibly wrong.** No `dotnet`/`nuget`
  CLI was available to test against; standard `NuGet.Config`
  `packageSourceCredentials` sends HTTP Basic by convention, but
  `withNugetAuth` only accepts Bearer today — the same mismatch PyPI had
  before its wrapper was made Basic-only (see `tests/nuget/README.md`).
  If a real client 401s, this is the first thing to check.
- Same as npm/PyPI: both live-proxied routes (service index, version
  list) bypass `cache.Gateway` — no credential, no per-upstream rate
  limit, no coalescing, no conditional requests. Only the cached package-
  content path gets any of those.
- Only `PackageBaseAddress` is rewritten in the service index — search,
  autocomplete, and every other v3 resource still point at the real
  `api.nuget.org`, so a client using them for anything beyond install/
  restore talks to the real service directly, unauthenticated by
  cachegate.
- Single fixed upstream — no per-tenant private-feed hostname.
- No `nuget push`/package-publish support — read-only cache.
