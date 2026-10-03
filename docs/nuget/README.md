# NuGet

kurra serves NuGet through [the v3 protocol](https://learn.microsoft.com/nuget/api/overview)
that `dotnet` and `nuget` use: a service index, the flat container (version
lists and package content), registration, search and autocomplete, and push. A
tenant has any number of NuGet **registries**, each either a mirror of a NuGet
v3 feed (nuget.org, Azure Artifacts, another kurra) or a hosted origin for its
own packages, never both. A registry's URL
is `/nuget/<slug>/`, its service index is `/nuget/<slug>/v3/index.json`, and
every tenant starts with a mirror whose slug is `nuget-org`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Caches a NuGet v3 feed named by the registry's `upstream_url`, the URL of its service index. `internal/registry/nuget` fetches from it; `internal/api/nuget_mirror.go` serves it. |
| `hosted` | kurra is the origin. Packages are pushed to it with `dotnet nuget push` and served from it by `internal/nugethosted`; a miss is a 404 and never a fetch from an upstream. |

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

A mirror works from its registry row. `upstream_url` is the URL of the feed's
service index (the seeded `nuget-org` mirror's is
`https://api.nuget.org/v3/index.json`), and the optional
`upstream_credential_id` references a shared upstream credential (see
[auth.md](auth.md)). The adapter is built per request, through the SSRF-safe
upstream client and the organization's private-network allowlist, and
rate-limited per upstream host.

**Discovery.** The service index is read live (credentialed, coalesced, with
conditional requests, and served stale when the upstream is down) and the
resources kurra serves are taken from it: the flat container
(`PackageBaseAddress/3.0.0`, required), the registration hives
(`RegistrationsBaseUrl` and its `/3.0.0-rc`, `/3.0.0-beta` and `/3.4.0` forms for
the plain hive, `/3.6.0` for the SemVer 2.0.0 hive; the plain, uncompressed hive
is preferred) and the search and autocomplete services. What a feed names is
remembered for five minutes, so a restore does not read the index once per
package. kurra only ever fetches from locations the upstream's own index names;
a document that is not a service index, or names no flat container, is a 502.

**Service index.** `GET /nuget/<slug>/v3/index.json` lists, under the registry's
own prefix, the flat container, the registration hives, search and autocomplete
that the upstream has. Everything else is left out: `PackagePublish`,
`SymbolPackagePublish` (a mirror takes no pushes), `RepositorySignatures` (it
makes .NET refuse every package that is not repository-signed, NU3004, and its
HTTPS URL could not point at kurra anyway), `Catalog`, `VulnerabilityInfo`,
`ReadmeUriTemplate` and any type kurra does not know. No upstream URL is left in
the document. The document has an `ETag` of its own, so a client revalidates
with a 304.

**Flat container.** `GET .../v3-flatcontainer/{id}/index.json` is the upstream's
version list, live and served stale when the upstream is down. `GET
.../v3-flatcontainer/{id}/{version}/{filename}` is cache-through, from the flat
container the index names, for `{id}.{version}.nupkg` and `{id}.nuspec` only:
the id and version are lowercased (NuGet requires it), the file name must be the
one the id and version give, and an id or version with anything but letters,
digits and `._+~-` is a 404, so a package cannot be fetched through another
package's path. Packages are cached under the registry's own storage prefix
(`<registry-id>/...`), so removing a registry removes its cache, and two mirrors
never share a cached object or a metadata copy. A package the upstream does not
have is a 404, as on nuget.org; any other upstream failure is a 502. HEAD works
on every route.

**Registration.** `GET .../v3/registration/{id}/...` and
`.../v3/registration-semver2/{id}/...` (index, `page/{lower}/{upper}.json` and
`{version}.json`) are the upstream's registration documents of the matching hive,
live with stale serving, with the `@id`, `parent`, `registration` and
`packageContent` URLs rewritten to the registry's own registration and flat
container routes (a `packageContent` on another host is built from the entry's id
and version). `listed`, `published`, `deprecation` and `vulnerabilities` are kept
as the upstream has them, so an unlisted version stays unlisted, and the catalog
URLs inside `catalogEntry` are left alone because the catalog is not proxied. A
hive the upstream does not offer is a 404, and a document that cannot be
rewritten is a 502. Gzipped hives are served decompressed.

**Search and autocomplete.** `.../v3/search` and `.../v3/autocomplete` forward
only `q`, `skip`, `take`, `prerelease`, `semVerLevel`, `packageType` (and `id`
for autocomplete) to the upstream's search service, limited to what nuget.org
allows (`take` 1000, `skip` 3000; a value that is not a number or a boolean is a
400). The registration URLs of the result point at the registry, and rows of ids
that must be refused (below) are dropped with `totalHits` reduced. Results are not
cached. The registry's credential is sent only to the service index's host: a
search service on another host (nuget.org's is) is queried anonymously.

**What fails closed.** A credential reference that cannot be resolved is a 502
on every route and nothing is sent upstream; an upstream 401 or 403 is a 502 as
well, so a client does not conclude that its own token is bad. A mirror with no
credential sends no `Authorization` header at all.

### Reserved and ever-published ids (a 404)

Before any cache or upstream access, every route that names an id asks whether
the id is reserved by a hosted registry of the organization or has ever been
published to a hosted registry of the tenant. If so the answer is a **404** with a
plain-text reason that names neither registry nor tenant, whatever the upstream or
the cache holds, including a package cached before the id was reserved and a stale
copy of a document. (Every other ecosystem's mirror answers 403.) A failed lookup
is a 502 and no upstream request is made. The ids are compared lowercase, and
search and autocomplete drop the rows of such ids instead.

The status is a 404 because NuGet.Client treats only a 404 as "this source has
no such package" and fails the whole restore on any other status unless the id is
kept away from that source with package source mapping. The consequences for
clients:

- With a hosted and a mirror source and no `<packageSourceMapping>`, the mirror
  lists no versions for the id and the hosted source supplies it; no
  `--ignore-failed-sources` is needed. Source mapping is recommended (it also stops
  `dotnet add package` from asking the mirror), not required.
- A public package of the same id cannot be chosen through the mirror, so
  dependency confusion is closed.
- The refusal is silent to the client. If the id exists only upstream (for
  example a public id that entered the ever-published record), restore reports
  "Unable to find package" (NU1101) with no hint that kurra refused it.
- Clients may keep a cached answer for up to 30 minutes (the NuGet HTTP cache), and
  a package already in the global packages folder is not asked for again, so a
  lifted denial can take that long to be seen.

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

- Mirror: service index, version list, registration, search and autocomplete
  proxied from the registry's own upstream with every URL under the registry's
  prefix, cache-through package-content fetch under the registry's storage prefix,
  stale serving, the registry's own upstream credential, and a 404 for reserved
  and ever-published ids.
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

- A mirror has no `VulnerabilityInfo`, catalog or README resource, so
  NuGetAudit has no vulnerability data through it, and it does not pass on the
  upstream's repository signatures. The catalog URLs inside registration entries
  still name the upstream.
- A mirror sends its credential to the service index's host only, so a feed
  whose flat container, registration or search lives on another host behind the
  same credential cannot be used with that credential yet.
- Metadata is revalidated with the upstream on every request (conditional, and
  stale copies are served when it is down), and the stale and discovery copies are
  kept in memory per instance.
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
