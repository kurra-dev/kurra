# NuGet

kurra serves NuGet through [the v3 protocol](https://learn.microsoft.com/nuget/api/overview)
that `dotnet` and `nuget` use: a service index, the flat container (version
lists and package content), registration, search and autocomplete, and push. A
tenant has any number of NuGet **registries**, each either a mirror of
nuget.org or a hosted origin for its own packages, never both. A registry's URL
is `/nuget/<slug>/`, its service index is `/nuget/<slug>/v3/index.json`, and
every tenant starts with a mirror whose slug is `nuget-org`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Caches nuget.org. `internal/registry/nuget` fetches `.nupkg` content; `internal/api/nuget.go` owns the routes. |
| `hosted` | kurra is the origin. Packages are pushed to it with `dotnet nuget push` and served from it by `internal/nugethosted`; a miss is a 404 and never a fetch from nuget.org. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"nuget",
"kind":"hosted","slug":"main"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an unknown
or removed slug is a 404 (plain text, `registry not found`), and the old
unprefixed `/nuget/v3/index.json` style paths no longer exist. A write to a
mirror is a 405. A client points at one registry:

```xml
<packageSources>
  <clear />
  <add key="acme" value="https://kurra.example/nuget/main/v3/index.json" />
</packageSources>
```

Use a source key of letters, digits and `_` if credentials come from
`NuGetPackageSourceCredentials_<key>` environment variables: other keys are
silently ignored by NuGet. Every URL a registry generates is built on
`KURRA_BASE_URL` and the registry's prefix, never on the request's `Host`.

Creating a hosted registry and pushing need the license's hosted-registry
feature. Reading, unlisting and relisting never do, so an organization whose
license lapses keeps serving and can still take a version out of search.

## Mirror

`GET /nuget/<slug>/v3/index.json` live-proxies nuget.org's service index through
`cache.Gateway.FetchMetadataLive`, rewriting only the `PackageBaseAddress`
resource to the registry's own flat-container route. `PackagePublish`,
`SymbolPackagePublish` and `RepositorySignatures` are dropped: a mirror takes no
pushes, and an advertised `RepositorySignatures` makes .NET refuse every package
that is not repository-signed (NU3004). Every other resource (registration,
search, autocomplete) still points at nuget.org, so a client using them talks to
the real service directly; kurra's own registration, search and autocomplete
routes answer 404 on a mirror.

`GET .../v3-flatcontainer/{id}/index.json` live-proxies the version list
(mutable) and `GET .../v3-flatcontainer/{id}/{version}/{filename}` is
cache-through. NuGet requires the `id` segment lowercase, so kurra lowercases it
the same way real flat-container URLs do before using it as both the upstream path
and the cache key. A mirror still fetches from the one built-in nuget.org
upstream and keeps the existing cache keys.

## Hosted

- **Service index.** Generated, with every resource under the registry's own
  prefix: `PackagePublish/2.0.0`, `PackageBaseAddress/3.0.0`,
  `RegistrationsBaseUrl` (plain hive) and `RegistrationsBaseUrl/3.6.0` (SemVer
  2.0.0 hive), `SearchQueryService` (up to `/3.5.0`) and
  `SearchAutocompleteService`. There is no `RepositorySignatures` and no
  `VulnerabilityInfo`.
- **Flat container.** The version list has every ready version, listed or not,
  as canonical lowercase versions in NuGet order. A `.nupkg` is served from
  storage with `Content-Length`; a `.nuspec` is served as the XML the package was
  pushed with. HEAD works on both. Any spelling of the version finds it
  (`1.0`, `1.0.0`, `1.0.0+build`), but the file name must restate the version in
  the URL. A storage failure, or an object missing under a ready version, is a
  502, not a 404 that NuGet would read as "not in this source".
- **Registration.** `GET .../v3/registration/{id}/index.json` holds every
  version inline below 128 versions; from 128 it lists pages of 64 whose items
  the client fetches from `.../registration/{id}/page/{lower}/{upper}.json`.
  Leaves are at `.../registration/{id}/{version}.json`. Each catalog entry
  carries the nuspec metadata (authors, description, title, tags, URLs, license,
  minimum client version, dependency groups), `listed`, `published` (nuget.org's
  1900 date for an unlisted version) and the URL of the `.nupkg`; a hosted
  registry has no catalog, so an entry is identified by its leaf URL. The plain
  hive leaves out SemVer 2.0.0 packages (a dotted prerelease label, build
  metadata, or a dependency range bound that is either); the
  `registration-semver2` hive has all of them.
- **Search and autocomplete.** `q` is split on whitespace and every word must
  occur in the package id, or in the title or tags of one of its versions; an
  empty `q` returns every package. `skip` is at most 3000 and `take` at most 1000
  (default 20). `prerelease=true` includes prerelease versions, `semVerLevel=2.0.0`
  includes SemVer 2.0.0 packages, `packageType` filters by package type, and
  every result has at least one `packageTypes` entry (`Dependency` by default), as
  `SearchQueryService/3.5.0` requires. An unlisted version is never shown, and a
  package with only unlisted versions does not appear. Autocomplete with `id`
  lists the listed versions of that package. Results come in package id order;
  `totalDownloads` is 0 and `verified` false.
- **Unlist and relist.** `dotnet nuget delete` is `DELETE
  .../v3/push/{id}/{version}`: as on nuget.org it unlists the version (204). It
  stays in the flat container and downloadable by exact version, so restore and
  lock files keep working, but it leaves search and is marked unlisted in
  registration. The id and version are matched as NuGet matches them, whatever
  spelling the client sends. `POST` to the same path lists it again (200, also
  when it is already listed). Unlisting is a visibility signal, not a removal: a
  leaked or malicious version must be removed by an administrator.
- No build provenance hook (`dotnet nuget push` uploads a bare `.nupkg`), no
  symbol packages, no repository signing.

### Push

- `PUT /nuget/<slug>/v3/push` and the same path with a trailing slash (which
  NuGet.Client appends, so the body is never sent twice). The body is multipart;
  the first part is the `.nupkg` whatever it is named (NuGet.Client names it
  `package`). The part is streamed to a temporary file while it is hashed, and
  the temporary file is removed on every outcome. The body is limited to
  `KURRA_NUGET_MAX_PUSH_BYTES` (250 MiB by default, nuget.org's limit), checked
  against `Content-Length` and again as the bytes arrive (413).
- The package must be a zip with exactly one `.nuspec` at its root, read with a
  4 MiB bound and parsed as XML in whichever schema namespace it declares. Id,
  version, authors and description are required (400 otherwise). Id, version and
  metadata always come from the nuspec.
- **Package ids are ASCII only** in this release: letters, digits and `_`,
  separated by single `.` or `-`, at most 100 characters. An id that nuget.org
  accepts but kurra does not (`Ünicode.Pkg`, 101 characters) is a 422 with
  `kurra accepts ASCII package ids only`; an id no feed accepts is a 400. Ids
  compare case-insensitively and a registry keeps the spelling of the first push.
- **Versions are immutable.** The identity of a pushed package is its lowercase
  id and canonical version: leading zeros and a zero fourth part are dropped
  (`1.0`, `1.0.0` and `1.0.0.0` are one version), prerelease labels compare
  without case, and build metadata is ignored. Pushing a version again, with any
  bytes, is 409 and the stored package is untouched.
- **A 409 means "this version is published", and nothing else does.**
  `dotnet nuget push --skip-duplicate` treats every 409 as success, so every other
  refusal is a different status: a version an administrator removed is 403 (it is
  never pushed again, because lockfiles may pin it), a push of the same version
  still in flight is 503 with `Retry-After`, an unsupported id is 422 and an
  invalid package is 400.
- **Publish order.** A short transaction creates the package row and inserts the
  version as a *pending* claim; the `.nupkg` is then written, with no transaction
  or lock held, to a content-addressed key
  `<registry-id>/nuget/blobs/sha256/<sha256>` under the registry's storage
  prefix; a second short transaction turns the claim ready. A concurrent push of
  the same version is refused before it touches storage; a failed write deletes
  the claim, and the package row too when it has nothing else, so the id is not
  held by a failed attempt. A pending version is neither listed, downloadable nor
  searchable. Concurrent first pushes of a new package all succeed.
- Purging a registry deletes its package and version rows (a purge hook) along
  with everything under its storage prefix.

## Current features

- Mirror: service index live-proxy with `PackageBaseAddress` rewriting, version
  list live-proxy, cache-through package-content fetch: same
  coalescing/fetch-mode/credential support as every fixed-upstream ecosystem.
- Inbound auth (`withNugetAuth`): Bearer, or HTTP Basic (password = token) after
  a `WWW-Authenticate: Basic` challenge, plus `X-NuGet-ApiKey` on writes.
- Hosted: `dotnet nuget push`, unlist and relist, the flat container,
  registration, search and autocomplete, per registry.

## Verified with real clients

The Go tests in `internal/nugethosted` run the real `dotnet` client (the
`mcr.microsoft.com/dotnet/sdk:8.0` image, skipped when docker or the image is
missing) against a router served over HTTP, against the in-memory and the
Postgres store: `dotnet pack`, `dotnet nuget push -k`, a duplicate push (409, and
success with `--skip-duplicate`), `dotnet restore` by exact version, by a
floating version and with a differently cased prerelease, a package with a
dependency, a wrong credential, `dotnet package search` and `dotnet nuget
delete`. `make test-clients-nuget` repeats the push, duplicate and restore checks
against an isolated stack over TLS.

## SLSA/in-toto build provenance

NuGet's real push protocol (`multipart/form-data` with the `.nupkg` as its one
part) has no attestation slot to recognize inline: neither `dotnet nuget push` nor
`nuget push` send anything beyond the package today, so there's no native hook
here the way npm/PyPI/Maven have (a kurra-specific extra multipart part would
need a *custom* publisher-side tool, not just recognition on kurra's side). The
generic fallback API (`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`,
see `docs/npm/README.md`) still works against a hosted NuGet package; nothing
populates it automatically yet.

## Missing features / known gaps

- Both live-proxied routes of a mirror go through
  `cache.Gateway.FetchMetadataLive`: credentialed, rate-limited against the
  per-upstream budget, coalesced, and revalidated with conditional requests.
- A mirror's service index leaves registration, search and autocomplete
  pointing at the real `api.nuget.org`, and a mirror always uses the one built-in
  upstream (its registry row's upstream URL and credential are not used yet).
- A hosted registry has no admin removal, restore or purge of a pushed version,
  no reserved id prefixes or strict mode, no check that a pushed id is not a
  public package a mirror would hide, and no audit events for pushes.
- Registration, search and the flat container carry no `ETag` or
  `Cache-Control`, and `VulnerabilityInfo` is not served, so NuGetAudit has no
  vulnerability data from a hosted registry.
- Search matches on id, title and tags only and is not ranked. It loads the
  registry's listed versions for the query, which is not sized for very large
  registries.
- Package ids are ASCII only.
