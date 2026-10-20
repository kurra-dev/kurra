# Composer

kurra serves [Composer repositories](https://getcomposer.org/doc/05-repositories.md#composer).
A tenant has any number of Composer **registries**, each either a mirror of an
upstream repository (Packagist itself, a private Packagist instance, a
Satis-generated static repo) or a hosted origin for its own packages, never
both. A registry's URL is `/composer/<slug>/`, which is what a project puts in
its `repositories`; every tenant starts with a mirror of
`https://repo.packagist.org` whose slug is `packagist`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Pull-through cache in front of one upstream repository. `internal/registry/composer` and `internal/api/composer.go` implement the protocol. |
| `hosted` | kurra is the origin. Packages are uploaded to it through an admin API and served from it by `internal/composerhosted`; a miss is a 404 and never a fetch from Packagist. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"composer",
"kind":"hosted","slug":"corp"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an
unknown or removed slug is a 404 (plain text, `registry not found`), and a path
without a slug, such as `/composer/packages.json`, is not served (the first path
element is read as a slug).

Creating a hosted registry and uploading to it need the license's
hosted-registry feature, checked per request. Reading, removing, restoring and
purging never do, so an organization whose license lapses keeps serving what it
uploaded and can still take it away.

Unlike a hostname-addressed ecosystem, a Composer repository URL accepts an
arbitrary path prefix, so registries share kurra's one listener and are told
apart by the path slug.

## Using a registry

```json
{
  "repositories": [
    { "type": "composer", "url": "https://kurra.example.com/composer/corp" },
    { "packagist.org": false }
  ],
  "require": { "acme/widgets": "^1.0" }
}
```

Credentials go in `auth.json` (or `COMPOSER_AUTH`) as HTTP Basic, matched by
host: any user name, a kurra token as the password. See [auth.md](auth.md).

A hosted registry holds only what was uploaded to it. Composer asks every
repository in order, so a package the hosted registry does not have is a 404
there and is then looked up in the next repository you list (the mirror, or
Packagist itself); a package a hosted registry has is never looked up publicly
by kurra. List the hosted registry first so its packages win.

## Mirrors

Every mirror is served from its own registry row: the adapter is built per
request from the row's `upstream_url`, so two mirrors of one tenant (for
example Packagist and a private Packagist) have different upstreams, different
credentials, separate caches and separate rate limits.

- `packages.json` and Packagist's "provider v2" per-package documents
  (`p2/{vendor}/{package}.json` and the `~dev` variant) are live-proxied
  through `cache.Gateway.FetchMetadataLiveStale`. Only the last good copy is
  kept: when the upstream is down, fails or is rate-limiting, that copy is served
  with a `Warning: 110`, `Age` and `X-Kurra-Stale` header. A package or file
  the upstream does not have is a `404`; an upstream `401`/`403` is a `502`, so
  Composer does not conclude its own token is bad. Documents are read with a size
  cap (over it is a `502`).
- `packages.json` is rewritten: `metadata-url` is set to the registry's own
  `p2/%package%.json` route, the security-advisory `api-url` to the registry's
  own advisory route, and the fields that would send Composer past kurra are
  stripped: the v1 provider fields (`providers-url`, `provider-includes`,
  `providers-lazy-url`), the download `mirrors`, `notify-batch` (download
  statistics posted to the upstream are write traffic kurra does not forward),
  and `list`, `search`, `providers-api` and `metadata-changes-url`, absolute URLs
  of the upstream's own endpoints that kurra does not proxy and that would send
  Composer to the upstream directly. Modern Composer (2.x) only consults
  `metadata-url`. A rewritten document is served with an `ETag` derived from its
  bytes, so a conditional request is a `304`; a mirror answers neither `HEAD` nor
  any write method (`405`, `Allow: GET`).
- Every `dist.url` in a `p2` document is rewritten, and per-dist `mirrors` are
  removed. A dist whose upstream document gives a `reference` and an archive
  `type` becomes `{kurra}/composer/{slug}/dists/{vendor}/{package}/{reference}.{type}`.
  That URL carries no token or secret and does not change between requests, so
  it is safe in `composer.lock`. Any other dist becomes
  `{kurra}/composer/{slug}/dist/{vendor}/{package}/{token}`: the token is signed
  (`registry.EncodeOpaqueUpstreamURL`), expires after 5 minutes, and is valid only
  for that registry, that package and the tenant that asked. The package name
  comes from the document's `packages` map (a minified version list leaves it out
  of every entry after the first), and big integers and HTML characters in the
  document are kept as they were. A document that cannot be rewritten is a
  `502`, never relayed as it came.
- A dist download is cache-through under the registry's own storage prefix, so
  removing the registry removes its cache, and two mirrors never share an
  entry. For a reference URL the cache is asked first; only on a miss are the
  package's `p2` and `~dev` documents read to find the URL the upstream names for
  that reference, so only a URL the upstream itself lists is ever fetched (the
  request is made through the SSRF-safe client and the organization's
  private-network allowlist). An unknown reference or type is a `404`.
- The registry's credential is sent to the repository's own origin (same scheme
  and host) and to no other host: a dist on GitHub or GitLab is fetched without
  it, and a redirect to another host drops it. A private repository that serves
  its dists itself is therefore credentialed.
- A rate-limited dist host (GitHub answers an anonymous download with `403` and
  `X-RateLimit-Remaining: 0`, or `429`) is a `503` with `Retry-After` set from the
  reset time and a body that explains the limit; Composer retries on it. kurra
  then holds further downloads back for that window without asking again.
- The security-advisory API (`api/security-advisories`) is served by kurra:
  Composer sends every required name to it, so names the tenant hosts, an
  organization reservation covers or the tenant has ever hosted are dropped,
  answered with no advisories, before the rest are forwarded to the upstream's
  own advisory API.
- Reserved names: a package that a hosted registry of the organization
  reserves, or that the tenant has ever hosted, is a `403` on `p2`, `~dev` and
  every dist route of every mirror, checked before the cache or the upstream is
  touched, so a copy cached earlier or a stale document is not served either.
  The message does not say which registry or tenant holds the name. A failed
  lookup is a `502`. The name is part of the route, a token is bound to its
  package and a reference is looked up under it, so a denied package cannot be
  fetched through another name's URL. Composer reads a `403` as an
  authentication failure, does not fall through to the next repository, and keeps
  using a `p2` document or a zip already in its own cache; list the hosted
  repository with `"canonical": true` (the default) or `only`/`exclude` to keep
  such names out of the public one.
- A mirror's upstream URL is validated when the registry is written (private
  networks refused unless the organization allowed them) and again at dial time.
- A mirror may reference a shared upstream credential
  (`upstream_credential_id`). One that cannot be resolved fails closed: `502`
  and nothing is sent upstream. No reference is an anonymous fetch with no
  `Authorization` header.
- The seeded `packagist` mirror has no credential. Its dist downloads from
  GitHub are anonymous (60 requests per hour per egress address); the registry
  API reports this in `warnings`, and dists already cached are not affected.
  A mirror write (`POST` outside the advisory route, `PUT`, `PATCH`, `DELETE`)
  is a `405`.

## Hosted registries

Composer has no client push protocol (a private repository is a document
Satis or private Packagist regenerates from stored packages), so uploading is an
admin API route: `POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages`, a
multipart form with `version` and the package source `zip`. The upload needs
the `composer:publish` permission and the hosted-registry license (`403`
otherwise); a mirror is `409` and an unknown registry `404`.

What an upload must satisfy:

- The version is a Composer version that is safe inside a URL path: `1.2.3`,
  `v1.2.3`, `1.2.3-beta1`, `1.2.3-RC2`, `dev-main`, `dev-feature/x`, `2.x-dev`.
  Versions that are the same release in another spelling (`1.0.0`, `v1.0.0`,
  `1.0.0.0`) are one version: the key is the `version_normalized` Composer itself
  compares on.
- The zip has `composer.json` at its root or exactly one directory deep (the
  layout of a GitHub archive download or `composer archive`); the shallowest wins
  and a vendored manifest further down is ignored. It is read with a 1 MiB bound
  and must be a JSON object.
- Its `name` is lowercase `vendor/name` by Composer's own
  [schema](https://getcomposer.org/doc/04-schema.md#name) (letters, digits, and
  single `_`, `.` or `-` separators, at most 255 characters).
- A `version` declared inside `composer.json` must be the version being
  uploaded.

The zip is streamed to a temporary file while sha256 and sha1 are computed, so
memory use does not depend on its size. `KURRA_COMPOSER_MAX_UPLOAD_BYTES`
(default 100 MiB) bounds it, checked against `Content-Length` and again as bytes
arrive (`413`); the form fields around it are bounded separately. The temporary
file is removed on every outcome.

A release is immutable: uploading a release that exists answers `409`, whatever
its bytes or its spelling. The version row is a claim made before the zip is
written, so a concurrent upload of the same version is refused before it touches
storage (`409`, with `Retry-After` while the claim is held), a failed write
releases the claim, and one winner's bytes are the only ones ever served. A
release that was removed earlier is never uploaded again (`409`): lock files may
pin it.

A dev version (`dev-main`, `2.x-dev`, `1.0.0-dev`) is a branch, and a branch
moves. Uploading it again is accepted (`201`) and replaces the earlier upload:
the new upload is what `~dev` lists, with a new `dist.reference` (the first 40
hex digits of the zip's sha256), so `composer update` sees the branch move and a
lock records exactly which upload it holds. The replaced upload is kept as
superseded and stays downloadable by its reference for the registry's retention
window (`retention_days`, 30 by default), counted from the moment it was
replaced, so a `composer.lock` that pins it keeps installing; after that its
download is a `404`. Only one upload of a dev version can be in flight at a time
(`409` with `Retry-After`). Dev versions are never tombstoned.

Every upload attempt is audited through the hosted-registry governance seam,
refused ones included (missing permission, missing license, invalid content,
conflicts), with the registry, package and version it named; a success records
the zip's sha256, size and reference, and, for a moved branch, the reference it
replaced.

The zip is stored at `<registry-id>/composer/blobs/sha256/<digest>` under the
registry's storage prefix, so removing the registry deletes it with the rest.
Documents come from the database; the zip is streamed from storage. A storage
failure on a download is a `502`, never a `404` that would let Composer ask the
next repository.

Served from `/composer/<slug>/`:

- `packages.json`: the repository root
  ([repository schema](https://getcomposer.org/doc/05-repositories.md#composer)):
  `metadata-url` (`.../p2/%package%.json`), `available-packages` (every package
  the registry holds a row for, sorted, an all-removed one included) and `list`
  (`.../packages/list.json`). The URLs are built on `KURRA_BASE_URL` and the
  registry's prefix, never on the request's `Host`. `available-packages` tells
  Composer which names this repository can answer, so it asks nothing else of
  it. No package is inlined.
- `packages/list.json`: `{"packageNames":[...]}`, the names the registry holds,
  narrowed by `?filter=` (a pattern in which `*` matches any run of characters,
  case-insensitive). Composer's `show --all` style listing reads it.
- `p2/{vendor}/{package}.json`: the tagged versions, as on Packagist
  ([metadata format](https://packagist.org/apidoc#get-package-data)), newest
  first. Each entry is the package's own `composer.json` with `name`, `version`,
  `version_normalized`, `time` (the moment the version became ready, at package
  level, in Packagist's `2006-01-02T15:04:05+00:00` format) and `dist` merged over
  it:
  `{"type":"zip","url":".../files/{vendor}/{package}/{version}/{reference}.zip","reference":"<40 hex>","shasum":"<sha1>"}`.
  A `source` in the uploaded manifest is dropped, because kurra serves only the
  zip. Composer verifies the shasum on download. The documents are not minified.
- `p2/{vendor}/{package}~dev.json`: the branch versions (`dev-*`, `N.x-dev`,
  `X.Y.Z-dev`). With no branch version listed it is a `404`, which Composer reads
  as "none".
- `files/{vendor}/{package}/{version}/{reference}.zip`: the stored zip of that
  upload. A version can itself contain a slash (`dev-feature/x`).

A package the registry never held, and a version or reference it never held, is
a `404` that never reaches an upstream. A package whose versions were all removed
keeps its rows: its plain `p2` document is `200` with an empty version list
(`{"packages":{"vendor/name":[]}}`) and it stays in `available-packages`, because
Composer treats a name found in a canonical repository as settled and does not
ask the repositories after it. A `404` there would let the name fall through to a
public package of the same name; the empty list does not. Verified with real
Composer 2.

**Validators.** Every document carries a strong `ETag` and `Last-Modified` and
`Cache-Control: private, no-cache` (it is a tenant's own content, and a removal
must reach clients at once). A package's `ETag` derives from its id, a revision
that every publish, supersede and flag change increments in the same
transaction, which document it is and the base URL; `Last-Modified` is the time
of its last change and moves forward by at least a second on every change. A
conditional request is answered `304` after reading one package row, with
`If-None-Match` or `If-Modified-Since`: Composer sends `If-Modified-Since` for
the documents its cache holds, and repeated updates are `304`s (verified with
real Composer 2). `packages.json` and `packages/list.json` take their `ETag` from
their bytes. A zip has the sha256 of its bytes as `ETag` and the time it became
ready as `Last-Modified`, answers `HEAD`, `Range` and `If-Range` (served from a
temporary copy, since storage streams whole objects) and `Accept-Ranges: bytes`.
Composer itself sends neither `HEAD` nor `Range`.

**Metering.** Reads of every document and zip are metered through the same seam
with the bytes served; a `HEAD`, a `304` and a miss are not reads.

**The abandoned flag.** Composer has no yank or delete in its repository
protocol. Its one convention for steering users away from a package is the
[abandoned](https://getcomposer.org/doc/04-schema.md#abandoned) flag, which
every version entry carries (`true`, or the replacement package's name) and
which `composer install` and `update` warn about. Set it with
`PUT /api/v1/tenants/{tenant}/registries/{registry}/composer-packages/{vendor}/{name}/abandoned`
(optional body `{"replacement":"vendor/other"}`) and clear it with `DELETE` on
the same path. It needs `composer:publish`, is not gated on the license,
is reversible, and is not a removal: the versions stay listed and downloadable
and nothing is tombstoned. Setting the flag it already has changes nothing and
does not move the validators. A flag in the uploaded `composer.json` is ignored;
the registry's flag decides. Each attempt is audited as a deprecation.

## Removal, restore and purge

Composer has no protocol-level delete, so an administrator removes content
through three admin routes under
`/api/v1/tenants/{tenant}/registries/{registry}/composer-packages`. Each takes a
JSON body naming the package (`vendor/name`) and, optionally, a version in any
spelling (`1.0.0`, `v1.0.0` and `1.0.0.0` are one release):

- `POST .../remove` (`composer:delete`) removes one version, or every published
  version of the package when no version is given.
- `POST .../restore` (`registries:admin`) works within the registry's
  `retention_days` of the removal (30 by default), serves the version again and
  clears a release's removed tombstone. After the retention period, once the
  version is purged, or for a version that is not removed, it is a `409`.
- `POST .../purge` (`registries:hard_delete`) marks a removed version (or every
  removed version of the package) purged and deletes its zip, unless another
  version row of the registry still references the same bytes. A published
  version is a `409`. It is repeatable, so a purge whose storage delete failed is
  retried by calling it again, and it is allowed on a registry that was itself
  removed.

None of them checks the license: a lapsed organization can still remove, restore
and purge what it uploaded. Each is audited through the governance seam
(`hosted.delete` with `via=admin`, `hosted.restore`, `hosted.purge`).

A removal turns the version row `removed` (with `removed_at` and `removed_by`) in
one transaction with a permanent removed tombstone on the package name and the
version's `version_normalized`, bumps the package's revision, and takes effect at
once: the version leaves the package's `p2` document (the `ETag` and
`Last-Modified` move), its zip answers `404` on `GET` and `HEAD`, and it is never
looked up on a mirror. The same version can never be uploaded again under any
spelling (`409`). The zip stays in storage until a purge, which keeps a permanent
`purged` tombstone. Removing every version of a package keeps the package row:
the name stays with the registry, its plain `p2` document is the empty list
described above, and a new version can be uploaded. A client that already has a
zip in its own Composer cache keeps installing it, since the cache is
Composer's; a clean cache cannot install a removed version from a lock.

A dev version is a branch and is never tombstoned. Removing it also removes the
uploads it superseded, so none stays downloadable by its reference, and the
branch can be uploaded again. Restoring it brings back its newest removed upload
and makes the earlier ones superseded again, with a new retention window; it is
a `409` when the branch was uploaded again after the removal. Replacing a dev
upload by uploading it again is not a removal and is not tombstoned.

The purge and the claim of an upload serialise on a per-registry lock, so an
upload never claims content that a purge is deleting. Purging a registry deletes
its rows through a purge hook and keeps the tombstones. The handler also answers
the ever-hosted release check: a package is released only when every one of its
versions, dev uploads included, in every hosted Composer registry of the tenant,
is purged.

### Pending uploads

An upload that crashes after it claimed its version leaves a `pending` row. A
periodic job (`internal/composerpackage/reaper`) deletes pending rows older than
a grace period, their package row when nothing else is in it, and the zips
nothing else references, which frees the version for a retry. It never touches a
`ready`, `superseded`, `removed` or `purged` row, checks no license, and records
each reap in the audit log. An upload that finishes after its claim was reaped is
told so (`409`, nothing is published). Two settings control it:
`KURRA_COMPOSER_PENDING_GRACE` (default `15m`) and
`KURRA_COMPOSER_REAPER_INTERVAL` (default `5m`).

### Namespace and trust

A Composer name is `vendor/name`, and a hosted registry reserves vendors: the
reservation `acme` covers every package `acme/...` and nothing else (`acmecorp/x`
is not covered). The vendor is compared case-insensitively. A glob such as
`acme-*` or a full package name is not a Composer reservation and is a `422`.
Organization-wide reservations are unique across the organisation: no two hosted
registries of one organisation may reserve the same vendor (a tenant admin's
reservation binds only its own tenant). They are managed with the shared
reservation routes (see [api.md](api.md#namespace-admin-api)).

**Strict mode.** It is on by default for a hosted registry: an upload whose
package vendor no reservation of the registry covers is refused with `403`, and
turning it off (`PATCH` the registry with `"strict_mode": false`, which needs the
license) admits every name. The check runs once the zip has been read and its
`composer.json` validated, so the refusal names the package the zip really holds.
Composer has no push client, so the answer is the admin API's error envelope:

```
HTTP/1.1 403 Forbidden
{"error":{"code":"forbidden","message":"no reservation of this registry covers the vendor \"acme\" of the package \"acme/demo\", and the registry is in strict mode: a user with the registries:admin permission must reserve the vendor on the registry, or turn strict mode off. Nothing was uploaded."}}
```

**The ever-hosted record.** Once a version is stored, the package's name
(`vendor/name`, lowercase) is written to the tenant's ever-hosted record, and the
tenant's Composer mirrors answer `403` for that package from then on: its `p2`
and `~dev` documents, its dists (copies cached earlier included) and its entry in
the advisory route (see [Mirrors](#mirrors)). The record is written after the
version is ready, not as part of its claim: it is another store, and a failed
upload must not leave a name behind. Recording is idempotent and is tried three
times; if it still fails the upload stands (the package is already served) and
`ever_hosted.record_failed` is audited, and the next upload of the name, a refused
duplicate included, records it. The record is per package: a mirror still serves
another package of the same vendor unless a reservation covers the vendor. The
same name in two hosted registries of a tenant is held once, against the
registry that uploaded it first.

**The public-name guardrail.** Uploading a name that a mirror already serves
would make every mirror of the tenant refuse that public package, which is rarely
intended. So before the first upload of a name that is not yet in the ever-hosted
record, kurra asks every Composer mirror of the tenant for the package's provider
document (`GET <upstream>/p2/<vendor>/<name>.json`) with the mirror's own
credential, through the same SSRF-guarded client, per-upstream rate limit and
backoff as a mirror fetch, with a 5 second limit and a bounded read. Mirrors that
share an upstream and a credential are asked once.

- The document exists (`200`): the upload is refused with `409`, naming the mirror
  and the override needed:

  ```
  HTTP/1.1 409 Conflict
  {"error":{"code":"conflict","message":"the name \"acme/demo\" is already public: the mirror packagist serves it, and a hosted registry would make every mirror of this tenant refuse it; a user with the registries:admin permission must record a shadow_public_override for the name first. Nothing was uploaded."}}
  ```

- `404`, `410` or `451` from every upstream: the name is not public and the
  upload goes ahead.
- An upstream that cannot answer (an error, a timeout, a throttling window, any
  other status): kurra's own records of the mirror decide, which are a provider
  document it fetched earlier (held in memory) or a dist it cached under
  `dists/<vendor>/<name>/`. A record refuses like a found name (the message says
  the cache holds a record); with no record the upload **fails open**, goes ahead
  and audits `guardrail.probe_unavailable`. A dist served through an opaque
  `dist/` token is cached under its upstream URL, which names no package, so it
  leaves no record.
- A vendor reservation is not probed, since a vendor is not a package name an
  upstream can be asked about; it only warns (`guardrail.public_prefix`) that the
  mirrors will refuse every package of the vendor, and the `201` carries the
  warning. `shadow_public_override` is refused on a vendor reservation.

A user with `registries:admin` accepts the shadowing with
`PUT /api/v1/tenants/{tenant_id}/shadow-overrides` (`{"ecosystem": "composer",
"name": "vendor/name"}`): it records who and when, is audited, is per tenant and
package, and a name with an override is not probed. Once such a package is
uploaded the mirrors refuse the public one.

**Releasing a name.** `DELETE .../ever-hosted?ecosystem=composer&name=vendor/name`
removes a name from the record so the mirrors may serve the public package again,
when every version of it is purged in every hosted registry of the tenant (or
with `confirm=true`). It is audited and works under a lapsed license. A
reservation that still covers the vendor keeps the mirrors refusing it.

**License lapse.** A lapsed hosted-registry license blocks uploading, adding a
reservation, changing strict mode and recording an override. Removal, restore,
purge, releasing a name and removing an override keep working, and reading is
never gated.

What the real client prints when a project asks the tenant's mirror for a package
the tenant hosts (Composer 2 does not show the body, only the status):

```
Loading composer repositories with package information
http://host.docker.internal:60119/composer/packagist could not be fully loaded (The 'http://host.docker.internal:60119/composer/packagist/p2/acme/demo.json' URL could not be accessed (HTTP 403): HTTP/1.1 403 Forbidden), package information was loaded from the local cache and may be out of date

In AuthHelper.php line 225:
  The 'http://host.docker.internal:60119/composer/packagist/p2/acme/demo.json' URL could not be accessed (HTTP 403): HTTP/1.1 403 Forbidden
```

The hosted registry itself still serves the package.

**Unsupported operations.** The repository protocol has no write operations: a
`POST`, `PUT`, `PATCH` or `DELETE` on any repository route answers `405` with
`Allow: GET, HEAD` and a message that points at the upload endpoint, changes
nothing, and is audited as an unsupported operation on a hosted registry. A
hosted registry advertises no security-advisory API, so Composer never posts to
it.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For Composer, the publish time is the later of `time` and `published-time`. The `p2` documents list every version as the upstream
does. The VCS time is the publisher's to choose, and a repository without `published-time` (Packagist provides it for recent
versions) reports nothing else, so a version is also held for the minimum age after this registry first saw it (the organization
setting `min_age_first_seen`, `enforce` by default; `off` only records the times). A version first requested here is refused until
the age has passed since that first lookup, however old its time says it is, which for an old Packagist version means one wait.
The lookup reads the package's whole `p2` document, so every version it lists is first seen at that moment. A version already
cached when the policy was enabled counts from when it was cached, matched on its dist reference. A request for a too-new version is
refused with `451` and a JSON `warning` that names the policy and the age it requires; Composer prints it as "Warning from <host>: ...".
A version whose dist has no usable `reference` is downloaded through a token link and is not covered by the minimum age at all;
Packagist states one for every version, other repositories may not.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how dist
archive bytes reach clients, for mirrors and hosted registries. The default is
`proxy`: kurra streams every byte. See [Delivery mode](../delivery-mode.md) for
the setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of a dist archive of at least
  `KURRA_REDIRECT_MIN_BYTES` is a `307` to a presigned URL on the tenant's
  bucket: `/composer/<slug>/dists/<vendor>/<package>/<reference>.<type>` and
  `/composer/<slug>/dist/<vendor>/<package>/<token>` on a mirror once cached, and
  `/composer/<slug>/files/<vendor>/<package>/<version>/<reference>.zip` on a
  hosted registry.
- **Always streamed through kurra:** `packages.json`, `p2/` metadata, the
  package list, the advisory route, every `HEAD`, small archives, and
  everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, stored and then
  redirected like a hit. In `direct` mode the miss streams to the client.
- An unauthenticated request is `401` and a reserved name is `403`, never a
  redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: Composer checks a dist against the `dist.shasum` in the metadata kurra
serves. A hosted registry always sets it. A mirror passes on what the upstream
sent, which is often empty, and for such a dist integrity rests on trusting the
bucket. Redirected bytes are metered as `bytes_redirected`, streamed bytes as
`bytes_served`.

## Missing features / known gaps

- **Verified with real Composer 2** (`composer:2` image): a hosted registry
  resolves the highest stable version of a requirement, installs it with the
  dist shasum verified and its package files extracted, installs a branch version
  from the `~dev` document, refuses a wrong token (`401`), and fails cleanly on a
  package it does not have and on an unknown registry. A mirror of Packagist's
  `psr/log` installs and the dist is a cache hit on a second cold install. A mirror
  with an upstream credential installs from a fake repository that records what it
  receives (see the client matrix below); a real private Packagist instance has
  not been tried.
- **Real-client matrix.** `make test-clients-run E=composer` (see `tests/README.md`)
  drives Composer 2 against two hosted registries and two mirrors of a throwaway
  repository: install and a pinned lock on a clean cache with the registry prefix
  in `packages.json` and the lock, duplicate uploads, a dev branch moving, strict
  mode, the abandoned flag, removal and restore, the empty list of an all-removed
  package that does not fall through, the mirror credential reaching only the
  repository's own host (never the second host an archive sits on), the mirror's
  `403` for a name a hosted registry uploaded (cached dist and advisory route
  included) and the `413` upload limit.
- **Superseded dev uploads are not swept.** A superseded upload stops being
  served when its retention window ends, but its row and zip stay until the
  package is purged; no job deletes them yet.
- **Verified with real Composer 2** (`composer:2` image): a project pinned by its
  lock cannot install a removed version from a clean cache, installs it again
  after a restore, and cannot after a purge; an all-removed package does not
  fall through to the same name in a later repository.
- **Verified with real Composer 2** (`composer:2` image): the mirror's `403` for a
  package the tenant hosts, shown above, while the hosted registry still serves
  it. The upload route's strict-mode `403` and guardrail `409` are admin API
  answers; there is no Composer client for them.
- **The guardrail cannot probe a vendor.** A vendor reservation only warns, so a
  public package under a reserved vendor is refused by the mirrors from then on
  without having been checked. An upstream that does not serve `p2` documents (a
  Satis repository that lists packages inline) answers `404` for every name, so
  the probe finds nothing there.
- **GitHub unauthenticated rate limits apply.** Dist downloads from GitHub are
  anonymous, since the registry's credential is never sent to a second host, so a
  cold cache on a large `composer install` can hit GitHub's anonymous limits.
  Cached archives are unaffected and a limited download is retried by Composer
  after `Retry-After`. There is no way yet to give kurra a GitHub token for dists.
- **Composer 1.x is not supported**: the v1 provider fields are stripped.
- **Not rewritten yet**: `source` blocks (Composer prefers `source` for dev
  versions and with `--prefer-source`, and clones from the VCS directly, past
  kurra and its deny list), inline `packages` and `includes` in a Satis-style
  `packages.json`, and the `filter` URL of Composer 2.10's malware filtering
  (it calls the upstream directly).
- Only a package zip is accepted; there is no VCS or `composer archive`
  integration, and a hosted registry exposes no search endpoint.
- A mirror proxies neither the upstream's `list` nor its `search`: they are
  stripped from `packages.json`, so `composer show --all` and `composer search`
  see nothing from a mirror.
- Hosted documents are not minified (Composer reads either form), and a package
  list of many thousand names makes `packages.json` large.

## Control coverage

<!-- controlcoverage:begin -->
Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Name reputation | ● Covered |  |  |
| Minimum release age | ● Covered |  | The later of the commit time in the package's metadata and Packagist's published-time. The commit time is the publisher's to choose, so a version is also held for the age after this registry first saw it. A dist the repository gives no reference for is outside the check. |
| Advisory blocking | ● Covered |  |  |
| License policy | ● Covered |  | From Packagist's package document, where the license is an SPDX identifier. |
| Registry signature | — Not offered |  | Packagist publishes nothing to verify a package against. |
| Build attestation | — Not offered |  | The registry publishes no build attestations. |
| Digest check | — Not offered |  | The dist.shasum in Packagist's metadata is empty for its GitHub archives, so there is nothing to hold a file to. |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control | Coverage | Needs | Detail |
| --- | --- | --- | --- |
| Registry signature | — Not offered |  | A Composer package carries no signature. |
| Build attestation | — Not offered |  | A Composer package carries no build attestation. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.
<!-- controlcoverage:end -->
