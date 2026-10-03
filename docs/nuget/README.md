# NuGet

A pull-through cache in front of NuGet's v3 protocol (`api.nuget.org`):
the service index, the flat-container version list, and flat-container
package content. `internal/registry/nuget` fetches `.nupkg` content;
`internal/api/nuget.go` owns the protocol: three routes instead of
one/two, because NuGet's v3 protocol itself is three documents.

`GET /nuget/v3/index.json` live-proxies the service index, rewriting only
the `PackageBaseAddress/*` resource's `@id` to kurra's own
flat-container route (every other resource, search and autocomplete, is
left pointing at the real service; kurra doesn't implement them).
`GET /nuget/v3-flatcontainer/{id}/index.json` live-proxies the version
list (mutable). `GET /nuget/v3-flatcontainer/{id}/{version}/{filename}`
is cache-through: NuGet requires the `id` segment lowercase, so kurra
lowercases it the same way real flat-container URLs do before using it
as both the upstream path and the cache key.

A tenant can also use kurra as the *origin* for its own NuGet packages,
part of the open-source build (`api.Deps.NuGetHosted`), gated on the
hosted-registry license for pushes only (reads and `nuget delete` keep
working after a license lapses), same
split npm/Maven's own publish support makes: every request checks a
tenant's own pushed package id first, falling through to the
api.nuget.org mirror only if nothing's been pushed by that id. When
configured, the service index's `PackagePublish/2.0.0` resource is also
rewritten, to kurra's own `PUT /nuget/v3/push`; unlike
`PackageBaseAddress`, this rewrite only happens for a deployment that
has publishing wired in; a router built without it leaves the entry
pointing at the real service. `nuget delete`'s real wire-protocol
`DELETE` is implemented too (as a full removal: see the gap below for
the unlist-vs-delete simplification this makes).
`internal/nugethosted` implements `api.NuGetHosted`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Service-index live-proxy with `PackageBaseAddress` rewriting, version-
  list live-proxy, cache-through package-content fetch: same
  coalescing/fetch-mode/credential support as every fixed-upstream
  ecosystem.
- Inbound auth (`withNugetAuth`): Bearer, or HTTP Basic (password = token)
  after a `WWW-Authenticate: Basic` challenge, plus `X-NuGet-ApiKey` on push.
- Self-hosted publish: a tenant's own pushed packages, kurra as origin
  rather than a mirror; pushes need the hosted-registry license. See the
  paragraph above and `internal/nugethosted`.

## SLSA/in-toto build provenance

NuGet's real push protocol (`multipart/form-data` with the `.nupkg` as
its one part) has no attestation slot to recognize inline: neither
`dotnet nuget push` nor `nuget push` send anything beyond the package
today, so there's no native hook here the way npm/PyPI/Maven have (a
kurra-specific extra multipart part would need a *custom* publisher-side
tool, not just recognition on kurra's side). The generic fallback API
(`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`, see
`docs/npm/README.md`) still works against a self-hosted NuGet package
today; nothing populates it automatically yet.

## Missing features / known gaps

- Both live-proxied routes (service index, version list) go through
  `cache.Gateway.FetchMetadataLive`: credentialed, rate-limited against the
  per-upstream budget, coalesced, and revalidated with conditional requests.
- Only `PackageBaseAddress` is rewritten in the service index: search,
  autocomplete, and every other v3 resource still point at the real
  `api.nuget.org`, so a client using them for anything beyond install/
  restore talks to the real service directly, unauthenticated by
  kurra.
- Single fixed upstream: no per-tenant private-feed hostname.
- **Self-hosted publish's own documented simplification**: `nuget
  delete` is treated as a full removal, not a real NuGet.org-style
  unlist (hidden from the index, still resolvable by direct URL). The
  auth-scheme risk noted above applies equally to the push/delete routes,
  since they
  reuse the same `withNugetAuth` middleware, worth live-verifying
  before relying on either in production.
