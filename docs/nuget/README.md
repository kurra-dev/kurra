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
  pushed with. HEAD works on both, as the
  [package base address resource](https://learn.microsoft.com/nuget/api/package-base-address-resource)
  requires of every URL. Any spelling of the version finds it
  (`1.0`, `1.0.0`, `1.0.0+build`), but the file name must restate the version in
  the URL. A storage failure, or an object missing under a ready version, is a
  502, not a 404 that NuGet would read as "not in this source".
- **Validators.** Every document answers `Cache-Control: private, no-cache` and a
  strong `ETag`, so a client may keep a copy and revalidate it; `If-None-Match`
  and `If-Modified-Since` answer 304. The service index's tag is derived from its
  bytes. The version list and every registration document (index, page, leaf, in
  each hive) carry a tag derived from the package row, which holds a revision
  that every push, every list or unlist that changes the flag and every
  deprecation change increments in the same transaction, together with
  `Last-Modified`; a 304 costs one indexed read of that row. A repeated unlist,
  relist or deprecation, a refused push and a failed write change nothing, so
  they do not move the tags. The documents of two registries never share a tag,
  because their URLs differ. A `.nupkg`'s tag is its sha256 and its
  `Last-Modified` the time it was published; the bytes of a version never change.
  A `.nupkg` also answers `Accept-Ranges: bytes` and serves `Range` and
  `If-Range` (from a temporary copy of the object, since storage streams whole
  objects); HEAD and 304 are answered from the version row without reading
  storage. NuGet.Client itself keeps responses for 30 minutes without
  revalidating them, so these validators serve proxies, browsers and other
  clients.
- **Registration.** `GET .../v3/registration/{id}/index.json` holds every
  version inline below 128 versions; from 128 it lists pages of 64 whose items
  the client fetches from `.../registration/{id}/page/{lower}/{upper}.json`.
  Leaves are at `.../registration/{id}/{version}.json`. Each catalog entry
  carries the nuspec metadata (authors, description, title, tags, URLs, license,
  minimum client version, dependency groups), `listed`, `published` (the time
  the version became ready; nuget.org's 1900 date for an unlisted version),
  `deprecation` when the version is deprecated (below) and the URL of the
  `.nupkg`; a hosted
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
  when it is already listed). Both need `nuget:delete`, which `nuget:publish`
  does not imply, are not gated by the license and are audited as `hosted.unlist` and `hosted.relist` with whether
  they changed anything; an unlist of a version that is already unlisted is 204
  and changes nothing. Unlisting is a flag, not a removal: it is reversible,
  nothing is deleted, tombstoned or purged, and republishing the version is
  still a 409. It is a visibility signal: a leaked or malicious version must be
  removed by an administrator.
- **Deprecation.** NuGet has no push-protocol call to deprecate a version, so
  kurra has an admin route: `PUT
  /api/v1/tenants/{tenant}/registries/{registry}/nuget-packages/{id}/versions/{version}/deprecation`
  with `{"reasons": ["Legacy"], "message": "...", "alternate_package": {"id":
  "Other.Package", "range": "[2.0.0,)"}}` (reasons are `Legacy`, `CriticalBugs`
  and `Other`; the alternate package and its range are optional, and a missing
  range means any version), and `DELETE` on the same path to clear it. The
  version's registration entry then carries the
  [deprecation object](https://learn.microsoft.com/nuget/api/registration-base-url-resource#package-deprecation)
  and `dotnet list package --deprecated` and Visual Studio show it, with the
  alternative. Like unlist it is a flag: the version stays listed and
  downloadable, nothing is tombstoned, the call is reversible, needs
  `nuget:publish`, is not gated by the license and is audited as
  `hosted.deprecate`. Setting the deprecation a version already has changes
  nothing. (NuGet.Client keeps registration for 30 minutes, so a change shows up
  in a client's next `list package` after that, or with a cold HTTP cache.)
- **Unsupported operations.** The documents are read-only: `POST`, `PUT`, `PATCH`
  and `DELETE` on the service index, flat container, registration, search and
  autocomplete are a 405 with `Allow: GET, HEAD`, and the wrong method on the
  push routes is a 405 naming the right one (`PUT` for `.../v3/push`, `DELETE,
  POST` for `.../v3/push/{id}/{version}`). On a hosted registry the attempt is
  audited as refused and unsupported; nothing changes. A symbol package
  (`.snupkg`, a package whose type is `SymbolsPackage`) pushed to the push
  resource is a 501 with a message naming symbol packages, and nothing is stored;
  `dotnet nuget push` sends no symbol package to a source that is not a symbol
  server, and the service index advertises no `SymbolPackagePublish`.
- **Audit and metering.** Every write attempt is audited through the hosted
  governance seam, refused ones included: the permission check is in the
  handlers so a refusal names the id and version it was about. A push is
  `hosted.publish` (with the canonical version, sha256 and size); each refusal is
  `hosted.refused` with the operation, status and reason, and an outcome of
  `refused` (permission, license, invalid package, removed version),
  `conflict` (duplicate, push in flight), `unsupported` or `failed` (storage or
  store error). A `.nupkg` or `.nuspec` download is metered as a read with the
  bytes served; a HEAD, a 304 and a miss are not reads.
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
  invalid package is 400. A push refused by strict mode or by the public-id
  guardrail is a 403 for the same reason (see [Namespace and
  trust](#namespace-and-trust)).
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
  with everything under its storage prefix. The tombstones stay.

## Removal, restore and purge

`nuget delete` only unlists a version, so an administrator removes content
through three admin routes under
`/api/v1/tenants/{tenant}/registries/{registry}/nuget-packages`. Each takes a
JSON body naming the package (any case) and, optionally, a version in any
spelling (`1.0`, `1.0.0` and `1.0.0+build` are one version):

- `POST .../remove` (`nuget:delete`) removes one version, listed or not, or
  every published version of the package when no version is given.
- `POST .../restore` (`registries:admin`) works within the registry's
  `retention_days` of the removal (30 by default), serves the version again and
  clears its removed tombstone. After the retention period, once the version is
  purged, or for a version that is not removed, it is a `409`.
- `POST .../purge` (`registries:hard_delete`) marks a removed version (or every
  removed version of the package) purged and deletes its `.nupkg`, unless another
  version row of the registry still references the same bytes. A published
  version is a `409`. It is repeatable, so a purge whose storage delete failed is
  retried by calling it again, and it is allowed on a registry that was itself
  removed.

None of them checks the license: a lapsed organization can still remove, restore
and purge what it pushed. Each is audited through the governance seam
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`). A refused
call is not audited.

A removal turns the version row `removed` (with `removed_at` and `removed_by`) in
one transaction with a permanent removed tombstone on the id and the canonical
version, bumps the package's revision, and takes effect at once: the version
leaves the flat-container list, registration and search (the `ETag` and
`Last-Modified` move), its `.nupkg` and `.nuspec` answer `404` on `GET` and
`HEAD`, a relist, unlist or deprecation of it is a `404`, and a hosted registry
never falls through to a mirror. The same version can never be pushed again under
any spelling (`403`, so `--skip-duplicate` does not hide it). The `.nupkg` stays
in storage until a purge, which keeps a permanent `purged` tombstone. Removing
every version of a package keeps the package row, so the id stays with the
registry and a new version can be pushed; its version list and registration are
`404`, which NuGet clients read as "this source has no such package".

What a client sees: a machine that already holds the package in its global
packages folder keeps using it, and one that cached the version list or
registration may see the version for up to the client's own HTTP cache lifetime
(30 minutes). A restore from a clean cache fails once the client asks again.

The purge and the claim of a push serialise on a per-registry lock, so a push
never claims content that a purge is deleting. Purging a registry deletes its
rows through a purge hook and keeps the tombstones. The handler also answers the
ever-hosted release check: an id is released only when every one of its versions,
in every hosted NuGet registry of the tenant, is purged.

### Pending pushes

A push that crashes after it claimed its version leaves a `pending` row. A
periodic job (`internal/nugetpackage/reaper`) deletes pending rows older than a
grace period, their package row when nothing else is in it, and the `.nupkg`s
nothing else references, which frees the version for a retry. It never touches a
`ready`, `removed` or `purged` row, checks no license, and records each reap in
the audit log. A push that finishes after its claim was reaped is told so (`503`
with `Retry-After`, nothing is published; run it again). Two settings control the
job: `KURRA_NUGET_PENDING_GRACE` (default `15m`) and `KURRA_NUGET_REAPER_INTERVAL`
(default `5m`).

## Namespace and trust

A hosted registry reserves id prefixes. A prefix is made of whole
dot-separated segments and is compared case-insensitively: reserving `Acme`
covers `Acme`, `Acme.Core` and `acme.core.deep`, but not `AcmeExtra`; the
notation nuget.org uses, a trailing `.*` (`Acme.*`), means the same. Reservations
made organization-wide are unique across the organisation: no two hosted
registries of one organisation may reserve overlapping prefixes (a tenant
admin's reservation binds only its own tenant). They are managed with the shared reservation
routes (see [api.md](api.md#namespace-admin-api)).

**Strict mode.** It is on by default for a hosted registry: a push whose id no
reservation of the registry covers is refused with `403`, and turning it off
(`PATCH` the registry with `"strict_mode": false`, which needs the license) admits
every id. The check runs once the whole package has been read and its nuspec
validated, so the client is still listening when the answer arrives. The refusal
is a `403` and never a `409`, because `dotnet nuget push --skip-duplicate` treats
every `409` as success and would report a refused push as published.

**The ever-hosted record.** Once a version is stored, the id is written to the
tenant's ever-hosted record (lowercase), and the tenant's NuGet mirrors answer
`404` for that id from then on: its version list, registration, `.nupkg` and
`.nuspec` (copies cached earlier included) and its rows in search (see
[Reserved and ever-published ids](#reserved-and-ever-published-ids-a-404)). The
record is written after the version is ready, not as part of its claim: it is
another store, and a failed push must not leave an id behind. Recording is
idempotent and is tried three times; if it still fails the push stands (the
package is already served) and `ever_hosted.record_failed` is audited, and the
next push of the id, a refused duplicate included, records it. The same id in
two hosted registries of a tenant is held once, against the registry that pushed
it first.

**The public-id guardrail.** Pushing an id a mirror already serves would make
every mirror of the tenant answer `404` for that public package, which is rarely
intended. So before the first push of an id that is not yet in the ever-hosted
record, kurra asks every NuGet mirror of the tenant whether its upstream has it:
it reads the flat container's address from the mirror's service index, then asks
for `GET <PackageBaseAddress><lowercase id>/index.json`, with the mirror's own
credential (sent to the service index's host only), through the same SSRF-guarded
client, per-upstream rate limit and backoff as a mirror fetch, with a 5 second
limit for the two requests and a bounded read. Mirrors that share an upstream and
a credential are asked once.

- The version list exists (`200`): the push is refused with `403`, naming the
  mirror and the override needed (below).
- `404` from every upstream: the id is not public and the push goes ahead.
- An upstream that cannot answer (an error, a timeout, a throttling window, a
  service index that is not one, any other status): kurra's own records of the
  mirror decide, which are a version list or registration document it fetched
  earlier (held in memory) or a file it cached under the id. A record refuses
  like a found id (the message says the cache holds a record); with no record
  the push **fails open**, goes ahead and audits `guardrail.probe_unavailable`
  naming the id and the mirrors that could not be asked. NuGet clients ask for
  lowercase ids, which is what the records are looked up under.
- A reservation is a prefix, which has no exact-name endpoint to ask about, so
  reserving is never probed: it only warns (`guardrail.public_prefix`, in the
  `201` body and the audit log) that the mirrors will refuse every id it covers.
  A reserved id that is public is still checked when it is pushed.

A user with `registries:admin` accepts the shadowing with
`PUT /api/v1/tenants/{tenant_id}/shadow-overrides` for the exact id: it records
who and when, is audited, is per tenant and id, and an id with an override is not
probed. The `shadow_public_override` flag of a reservation applies to an exact
name only, so on a prefix reservation it is refused with `422`. Once such a
package is pushed the mirrors refuse the public one.

**Releasing an id.** `DELETE .../ever-hosted?ecosystem=nuget&name=<id>` removes an
id from the record so the mirrors may serve the public package again, when every
version of it is purged in every hosted NuGet registry of the tenant (or with
`confirm=true`). It is audited and works under a lapsed license. A reservation
that still covers the id keeps the mirrors refusing it. Clients may keep the old
answer for up to 30 minutes.

**License lapse.** A lapsed hosted-registry license blocks pushing, adding a
reservation, changing strict mode and recording an override. Unlist, relist,
deprecation, removal, restore, purge, releasing an id and removing an override
keep working, and reading is never gated.

What `dotnet` prints. It shows only the status line of a refused push, never the
body, so the reason (which names the missing reservation or the mirror and the
override) is in the response and the audit log, not on the console. A refused
push, whatever the reason, prints:

```
Pushing Acme.Core.1.0.0.nupkg to 'http://127.0.0.1:62440/nuget/main/v3/push'...
  PUT http://127.0.0.1:62440/nuget/main/v3/push/
  Forbidden http://127.0.0.1:62440/nuget/main/v3/push/ 60ms
error: Response status code does not indicate success: 403 (Forbidden).
```

and the same with `--skip-duplicate`, which exits non-zero too. A restore that
asks the tenant's mirror for an id the tenant hosts finds nothing there:

```
/work/app2/app2.csproj : error NU1101: Unable to find package Acme.Core. No packages exist with this id in source(s): kurra
```

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how
package bytes reach clients, for mirrors and hosted registries. The default is
`proxy`: kurra streams every byte. See [Delivery mode](../delivery-mode.md) for
the setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a `.nupkg` on
  `/nuget/<slug>/v3-flatcontainer/<id>/<version>/` of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or pushed (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** `.nuspec` files, the service index, version
  lists, registration documents, search and autocomplete, every `HEAD`, small
  packages, and everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a reserved id is `404`, never a
  redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: kurra gives NuGet clients no checksum to verify a package against, so
with `redirect` a package's integrity rests on trusting the bucket: anyone who
can write to it can change what clients receive. Use `proxy` where that matters.
Redirected bytes are metered as `bytes_redirected`, streamed bytes as
`bytes_served`.

## Current features

- Mirror: service index, version list, registration, search and autocomplete
  proxied from the registry's own upstream with every URL under the registry's
  prefix, cache-through package-content fetch under the registry's storage prefix,
  stale serving, the registry's own upstream credential, and a 404 for reserved
  and ever-published ids. A package is held to the SHA-512 in its catalog entry
  before it is stored; a feed with no catalog is served without that check.
- Inbound auth (`withNugetAuth`): Bearer, or HTTP Basic (password = token) after
  a `WWW-Authenticate: Basic` challenge, plus `X-NuGet-ApiKey` on writes.
- Hosted: `dotnet nuget push`, unlist and relist, deprecation, the flat
  container, registration, search and autocomplete, per registry, with validators,
  Range on packages, audited writes and metered downloads; administrative
  removal with restore and purge and the pending-claim reaper; strict mode, the
  ever-hosted record that feeds the mirrors' deny list, the public-id guardrail
  with admin overrides, and release of ids.

## Verified with real clients

The Go tests in `internal/nugethosted` run the real `dotnet` client (the
`mcr.microsoft.com/dotnet/sdk:8.0` image, skipped when docker or the image is
missing) against a router served over HTTP, against the in-memory and the
Postgres store: `dotnet pack`, `dotnet nuget push -k`, a duplicate push (409, and
success with `--skip-duplicate`), `dotnet restore` by exact version, by a
floating version and with a differently cased prerelease, a package with a
dependency, a wrong credential (for a restore, a push and an unlist),
`dotnet package search`, `dotnet nuget delete`, a pack with a symbol package, and
`dotnet list package --deprecated`, which shows a deprecated version with its
reason and alternative and shows nothing once the deprecation is cleared. A
further test removes a pushed version through the admin routes: an
exact-version restore from a clean cache fails with `NU1101` while it is
removed, works after the restore and fails for good after a purge, and a push of
the removed version is a `403` throughout. Another runs strict mode, the
public-id guardrail and an override through `dotnet nuget push` (a refusal is a
`403`, also with `--skip-duplicate`) and shows the tenant's mirror answering
`NU1101` for an id the tenant hosts while the hosted registry restores it.
`make test-clients-run E=nuget` runs the real `dotnet` against an isolated stack over
TLS, with two hosted registries and two mirrors of a throwaway feed: push and
restore, registry-prefixed URLs (service index, registration, the assets file,
the restored package's recorded source and a lock file's content hash),
duplicates and strict mode, unlist and relist, deprecation, removal and
restore, independent ids across registries, a mirror's credential reaching only
the service index's host, the public-id guardrail and its override, the 404 for
ids a hosted registry published (cached copies included, also with a hosted and
a mirror source together) and the oversize push limit.

## SLSA/in-toto build provenance

NuGet's real push protocol (`multipart/form-data` with the `.nupkg` as its one
part) has no attestation slot to recognize inline: neither `dotnet nuget push` nor
`nuget push` send anything beyond the package today, so there's no native hook
here the way npm/PyPI/Maven have (a kurra-specific extra multipart part would
need a *custom* publisher-side tool, not just recognition on kurra's side). The
generic fallback API (`POST/GET /api/v1/tenants/{tenant_id}/artifacts/provenance`,
see `docs/npm/README.md`) still works against a hosted NuGet package; nothing
populates it automatically yet.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For NuGet, the publish time is the `published` field of the registration entry. The registration index and pages and the
flat-container version list show every version as the upstream does, so a restore that selects a too-new package is refused with
`451` and a message that names the policy and the age it requires. `dotnet` prints only the status, not the message.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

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
- The public-id check asks the flat container's version list of the lowercase id
  of each mirror's upstream. A feed that answers `404` for every id there (a
  private feed without a flat container) is never found, and a mirror whose
  service index cannot be read counts as unreachable.
- `dotnet` prints only the status line of a refused push, so the reason is not
  visible on the console; it is in the response body and the audit log.
- The cache fallback of the guardrail looks for records under the lowercase id,
  as clients ask for it; a record kept under another spelling is not found.
- Removal is not time-driven: a removed version stays until an administrator
  purges it, there is no job that purges after the retention period, and
  unlisted versions are never removed by one.
- A hosted registry serves no `VulnerabilityInfo`, so NuGetAudit has no
  vulnerability data from it (a restore with auditing enabled succeeds and
  warns of nothing). Search results carry no validators.
- Search matches on id, title and tags only and is not ranked. It loads the
  registry's listed versions for the query, which is not sized for very large
  registries.
- Package ids are ASCII only.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  |  |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  |  |
| Registry signature | ● Covered |  | Registry signature: the repository signature on each package. A package can also carry its author's signature: it must hold, but no author certificate is trusted, so only the repository vouches. |
| Build attestation | — Not offered |  | NuGet's protocol carries no build attestation with a package. |
| Digest check | ● Covered |  | The SHA-512 packageHash in the catalog entry a registration leaf links to. A feed with no catalog entry states none, and the file is fetched without one. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | ✕ Gap |  | A .nupkg can carry its author's signature, which a hosted registry does not check. |
| Build attestation | — Not offered |  | A NuGet push carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
