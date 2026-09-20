# NuGet

A pull-through cache in front of NuGet's v3 protocol (`api.nuget.org`):
the service index, the flat-container version list, and flat-container
package content. `internal/registry/nuget` fetches `.nupkg` content;
`internal/api/nuget.go` owns the protocol — three routes instead of
one/two, because NuGet's v3 protocol itself is three documents.

`GET /nuget/v3/index.json` live-proxies the service index, rewriting only
the `PackageBaseAddress/*` resource's `@id` to kurra's own
flat-container route (every other resource — search, autocomplete — is
left pointing at the real service; kurra doesn't implement them).
`GET /nuget/v3-flatcontainer/{id}/index.json` live-proxies the version
list (mutable). `GET /nuget/v3-flatcontainer/{id}/{version}/{filename}`
is cache-through — NuGet requires the `id` segment lowercase, so kurra
lowercases it the same way real flat-container URLs do before using it
as both the upstream path and the cache key.

A tenant can also use kurra as the *origin* for its own NuGet packages
— an **enterprise-only capability** (`api.Deps.NuGetPublish`), same
split npm/Maven's own publish support makes: every request checks a
tenant's own pushed package id first, falling through to the
api.nuget.org mirror only if nothing's been pushed by that id. When
configured, the service index's `PackagePublish/2.0.0` resource is also
rewritten, to kurra's own `PUT /nuget/v3/push`; unlike
`PackageBaseAddress`, this rewrite only happens for a deployment that
has publishing wired in — an unconfigured/OSS deployment leaves it
pointing at the real service. `nuget delete`'s real wire-protocol
`DELETE` is implemented too (as a full removal — see the gap below for
the unlist-vs-delete simplification this makes).
`api.NuGetPublishExtension` is the extension-point seam this plugs into.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Service-index live-proxy with `PackageBaseAddress` rewriting, version-
  list live-proxy, cache-through package-content fetch — same
  coalescing/fetch-mode/credential support as every fixed-upstream
  ecosystem.
- Bearer-token inbound auth.
- **Enterprise-only:** self-hosted publish — a tenant's own pushed
  packages, kurra as origin rather than a mirror. See the paragraph
  above and `enterprise/nugetpublish`.

## SLSA/in-toto build provenance

NuGet's real push protocol (`multipart/form-data` with the `.nupkg` as
its one part) has no attestation slot to recognize inline — neither
`dotnet nuget push` nor `nuget push` send anything beyond the package
today, so there's no native hook here the way npm/PyPI/Maven have (a
kurra-specific extra multipart part would need a *custom* publisher-side
tool, not just recognition on kurra's side). The generic fallback API
(`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance` — see
`docs/npm/README.md`) still works against a self-hosted NuGet package
today; nothing populates it automatically yet.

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
  kurra.
- Single fixed upstream — no per-tenant private-feed hostname.
- **Self-hosted publish's own documented simplification**: `nuget
  delete` is treated as a full removal, not a real NuGet.org-style
  unlist (hidden from the index, still resolvable by direct URL). The
  auth-scheme risk noted above applies equally to the push/delete routes,
  since they
  reuse the same `withNugetAuth` middleware — worth live-verifying
  before relying on either in production.
