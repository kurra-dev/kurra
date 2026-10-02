# RubyGems

kurra serves RubyGems through [the compact index
protocol](https://guides.rubygems.org/rubygems-org-compact-index-api/) that
Bundler uses: `versions`, `names`, `info/<gem>` and `.gem` downloads. A tenant
has any number of RubyGems **registries**, each either a mirror of a gem source
(rubygems.org or any compact-index server) or a hosted origin for its own gems,
never both. A registry's URL is `/rubygems/<slug>/`; every tenant starts with a
mirror of rubygems.org whose slug is `rubygems`.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Registries

| Kind | What it does |
|---|---|
| `mirror` | Caches the gem source its `upstream_url` names. `internal/registry/rubygems` fetches `.gem` files and live-proxies the index documents; `internal/api/rubygems.go` and `rubygems_mirror.go` own the routes. |
| `hosted` | kurra is the origin. Gems are pushed to it with `gem push` and served from it by `internal/rubygemshosted`; a miss is a 404 and never a fetch from rubygems.org. |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"rubygems",
"kind":"hosted","slug":"main"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an unknown
or removed slug is a 404 (plain text, `registry not found`), and the old
unprefixed `/rubygems/versions` style paths no longer exist. A write to a mirror
is a 405.

Creating a hosted registry and `gem push` need the license's hosted-registry
feature. Reading and yanking never do, so an organization whose license lapses
keeps serving and can still take a version out of service.

## Mirror

A mirror works from its own registry row: `upstream_url` is the base URL of the
upstream gem source (the seeded mirror's is `https://rubygems.org`) and the
optional `upstream_credential_id` names the shared upstream credential it
fetches with. Two mirrors of one tenant with different upstreams and
credentials are independent: each has its own cache entries, its own rate-limit
bucket (keyed by the upstream's host) and its own stored gems. A mirror with no
credential fetches anonymously (no `Authorization` header at all); one whose
credential cannot be resolved (another tenant's, deleted, undecryptable) fails
closed with a 502 before any request is made. The credential goes to the
upstream's own host only.

Neither index document embeds a URL (a client derives a `.gem`'s location from
the fixed `gems/<name>-<version>[-<platform>].gem` convention), so nothing is
ever rewritten. `GET /rubygems/<slug>/versions`, `names` and `info/{name}` are
live-proxied through the gateway (credentialed, rate-limited, coalesced, and
served stale with `Warning: 110`, `Age` and `X-Kurra-Stale: true` when the
upstream is unreachable or throttling); a 401 or 403 from the upstream is a 502,
so the client does not conclude its own token is bad. The `info` route runs the
reputation gate; `versions` and `names` do not (no single package name to
check). Names and file names are checked before they reach a URL or a storage
key, and documents are read with a size cap.

The `ETag` of `versions`, `names` and `info` is the quoted MD5 of the exact body
served, which is what Bundler 2.x checks the file it assembled against; for an
unfiltered document it is the value rubygems.org itself sends. Each document also
carries a `Repr-Digest` (`sha-256`) of the whole body, which newer Bundlers check
an appended range against, and `Accept-Ranges: bytes`. A matching `If-None-Match`
is a 304, a `Range` is a 206 with the validators of the whole document (416 past
the end), and HEAD answers the headers. Both are computed here from the bytes
served, never taken from the upstream's response, so a filtered document is
consistent with itself. A gem file's HEAD is a 405: a HEAD must not fill the
cache.

`GET /rubygems/<slug>/gems/{filename}` is cache-through and verified against the
`checksum:` of its `info` line (a mismatch is 502 and nothing is cached; a gem
with no checksum on its line is cached as before); a gem the upstream does not
have is a 404. The gem is stored under the registry's own storage prefix, so
removing the registry removes its cache. The filename is deliberately not parsed
into a name and version: a platform suffix can contain hyphens (`x86_64-linux`,
`universal-darwin-20`), so the name is matched against the index lines instead.

A gem the upstream yanked after it was cached is a 404, as it is upstream
(rubygems.org deletes the file on a yank). The check reads the `-VERSION` entries
of the mirror's current `versions` document, kept for two minutes in memory and
refreshed whenever `versions` is served; when the upstream cannot be asked the
cached gem is served.

### Reserved names

Before any cache or upstream access, a mirror asks whether the tenant's hosted
registries reserve a gem name or have ever published it (case is folded). A
reserved name is a 403 with a plain-text reason on `info` and download requests,
also when a copy is cached or a stale document exists; the reason does not say
which registry or tenant holds the name. A file name can belong to more than one
gem (`a-1-2.0.gem` is `a` 1-2.0 or `a-1` 2.0), so it is checked under every name
it can belong to. `versions` and `names` have the denied gems removed (with an
ETag for the filtered body), so a cold Bundler reports an unknown gem; a
Bundler with the gem's `info` already cached still fails at the `.gem` 403. A
failed lookup is a 502 on every route.

## Hosted

- **Bundler only.** A hosted registry serves the compact index and `.gem`
  files. The legacy Marshal indexes (`specs.4.8.gz`, `latest_specs.4.8.gz`,
  `prerelease_specs.4.8.gz`, `quick/Marshal.4.8/*`) and `api/v1/dependencies` are
  answered 404 with a plain-text explanation, so `gem install --source` against a
  hosted registry fails (`gem` prints `bad response Not Found 404` for
  `specs.4.8.gz`; it does not show the body). Use `bundle install`.
- **`gem push`** (`POST /rubygems/<slug>/api/v1/gems`, raw `.gem` body, the API
  key as the raw `Authorization` header): the gem is streamed to a temporary file
  while it is hashed, validated, and stored. See [Push](#push).
- **`gem yank`** (`DELETE .../api/v1/gems/yank`) is a removal, as it is on
  [rubygems.org](https://guides.rubygems.org/removing-a-published-gem/): the
  version leaves `info`, gets a `-` prefix in `versions`, its `.gem` answers 404
  at once, and the name, version and platform can never be pushed again. There is
  no unyank: the route does not exist. A second yank of the version is a 422
  (`The version ... has already been yanked.`), an unknown gem or version a 404,
  and a token without `rubygems:publish` a 403. See [Removal](#removal).
- The compact index is built from the stored rows on every read. `versions`
  carries a `created_at` header and, per gem, its versions (removed ones with a
  `-` prefix) and the md5 of its `info` document. Each `info` line ends with the
  gem's `checksum:` (sha256 of the `.gem`), `ruby:` when it has a
  `required_ruby_version`, and `created_at:`, the time the version was published
  (UTC, RFC 3339), which Bundler's `cooldown` setting reads to hold back versions
  that are too new. A gem all of whose versions were removed answers an empty
  `info` document, as rubygems.org does. Validators, ranges and HEAD are as
  described for a mirror above. `versions` is regenerated rather than appended
  to, so after a publish Bundler's ranged request gets a 206 that fails its
  digest check and it fetches the document whole; `info` documents usually grow at
  the end and append cleanly, and after a yank Bundler gets a 416 and fetches
  again. Both are the protocol's own fallbacks.
- **Downloads** (`gems/{filename}`) carry a strong `ETag` (the sha256, the same
  value as the `info` checksum), `Last-Modified`, `Content-Length` and
  `Accept-Ranges`, and answer conditional GETs and HEAD from the version row
  without reading the content. A `Range` request is served from a temporary copy
  of the object, because storage streams whole objects only. A HEAD or 304 is not
  metered; a download is, through the hosted-registry audit seam.
- **Unsupported operations** answer in plain text, which `gem` prints, change
  nothing and are audited: `gem owner --add` and `--remove` (`POST` and `DELETE
  .../api/v1/gems/{name}/owners`) and the key requests of `gem signin` (`GET` and
  `POST .../api/v1/api_key`) are 501 pointing to kurra's roles and tokens;
  `gem owner --list` (`owners.yaml`, `owners.json`) is a 404 for a gem the registry
  does not have and a 501 otherwise.
- **Writes are audited**, including refused ones. Every `gem push`, `gem yank`,
  owner and key attempt records an event with the gem and version it named, the
  operation, the outcome and the reason: `hosted.publish` and `hosted.delete` for
  the successes and `hosted.refused` for each refusal (missing permission, license,
  invalid gem, a version that exists, was removed or is being pushed, an unknown
  version, an unsupported operation). The `rubygems:publish` permission is checked
  in the handler, so a refused attempt is recorded too; a mirror answers 403 for a
  token without it and 405 for one with it.
- No build provenance hook (`gem push` uploads a bare `.gem`).
- Only runtime dependencies are indexed, and `required_rubygems_version` is not.
- An empty registry has no compact index to use: Bundler falls back to the legacy
  index and stops at `specs.4.8.gz` (`bad response Not Found 404`; Bundler does not
  show the body, which says the registry has no gems yet).

### Removal

`gem yank` and an administrator's removal are one operation. Either moves a
version to the removed state (`removed_at`, `removed_by`) in one transaction with a
permanent `removed` tombstone on its canonical name, version and platform, so the
version can never be pushed again in any spelling (`1.0` and `1.0.0` are one
version), and a lockfile that pins it no longer installs: the `.gem` answers 404 at
once on every route and never reaches a mirror, `info` drops the line and
`versions` marks it with a `-`. A platform build is removed on its own (`gem yank
--platform`, or the `platform` query parameter below) and leaves the other
platforms of the version alone. The `.gem` object stays in storage until the
version is purged.

`gem yank` cannot be undone by the client, but an administrator can undo it
within the retention period. The removal routes are admin API calls under
`/api/v1/tenants/{tenant_id}/registries/{registry_id}/rubygems-gems/{name}`, the
gem name in any letter case and the version in any spelling of the release. None
of them is license-gated, so a lapsed organization can still remove, restore and
purge.

| Call | Permission | Effect |
| --- | --- | --- |
| `DELETE .../{name}/{version}[?platform=]` | `registries:admin` | Removes one published version, as `gem yank` does. |
| `DELETE .../{name}` | `registries:admin` | Removes every published version of the gem, on every platform. |
| `POST .../{name}/{version}/restore[?platform=]` | `registries:admin` | Restores a removed version. |
| `POST .../{name}/{version}/purge[?platform=]`, `POST .../{name}/purge` | `registries:hard_delete` | Deletes the content of removed versions for good. |

Restore needs the version removed no longer ago than the registry's
`retention_days` (30 by default), whether `gem yank` or an administrator removed
it. It sets the version back to `ready`, clears the `removed` tombstone, and the
version is served, listed in `info` and unmarked in `versions` again. After
retention, after a purge, or for a version that is not removed, restore is a
`409`.

Purge marks removed versions `purged`, keeps a permanent `purged` tombstone and
deletes the `.gem` objects that no other version row of the registry references
(versions with identical bytes share one object, which survives until the last of
them is purged). The `-` marker stays in `versions`. The delete runs under a
registry-wide lock that a push's claim also takes, so a push never claims content
that is being deleted. It is repeatable: a purge whose delete failed leaves the
rows purged, and calling it again repeats the delete. A version must be removed
first (`409` for a published one; purging a gem with a published version is a
`409` too), and a purge also works on a removed registry.

Removing a gem keeps its row, so the name stays the registry's and new versions
push at once. The ever-hosted release check asks whether every version of a name
is purged, across the tenant's hosted RubyGems registries. Removal, restore and
purge are audited as `hosted.delete` (with `via=admin`, or `operation=yank` for
`gem yank`), `hosted.restore` and `hosted.purge`.

### Pending claims

A push that dies between its claim and its finish leaves a `pending` version row
that answers `409` with `Retry-After` for that version. A periodic job
(`internal/rubygemspackage/reaper`, a River job, no entitlement check) deletes
pending rows older than `KURRA_RUBYGEMS_PENDING_GRACE` (default 15m) every
`KURRA_RUBYGEMS_REAPER_INTERVAL` (default 5m), with the gem row when nothing else
is in it and the objects only the claim used (never one a ready, removed or purged
row still references). It never touches `ready`, `removed` or `purged` rows. A
push that finishes after its claim was reaped answers `409` ("took too long") and
publishes nothing. Each reap is audited (`hosted.pending_reaped`).

### Push

- The `.gem` is a tar archive of `metadata.gz`, `data.tar.gz` and, when present,
  `checksums.yaml.gz`. `metadata.gz` is parsed for the name, version, platform,
  runtime dependencies and `required_ruby_version` (at most 4 MiB once
  decompressed). `data.tar.gz` must be gzip. When the gem carries
  `checksums.yaml.gz`, its SHA256 and SHA512 for the other two entries must match
  the bytes received, or the push is 400. A gem without it is accepted, as older
  gems have none. Nothing is extracted from the archive.
- The gem name must be one rubygems.org accepts: ASCII letters, digits, `-`, `_`
  and `.`, starting with a letter or digit, containing a letter, at most 255
  characters. Names compare case-insensitively and a registry keeps the spelling
  of the first push; another letter case of an existing gem is a 409.
- The checksum in `info` is the sha256 of the received bytes, never a value the
  client supplied. The body is limited to `KURRA_RUBYGEMS_MAX_PUSH_BYTES` (100 MiB
  by default), checked against `Content-Length` and again as the bytes arrive
  (413).
- **Versions are immutable, per platform.** The identity of a pushed gem is its
  name, canonical version and platform: `1.0` and `1.0.0` are one version, and
  `1.0.0` and `1.0.0-java` are two. Pushing a version again, with any bytes, is
  409 with the text `gem push` prints (`Repushing of gem versions is not
  allowed.`), and the stored gem is untouched. A version an administrator removed
  is never pushed again (409), because lockfiles may already pin it.
- **Publish order.** A short transaction creates the gem row and inserts the
  version as a *pending* claim; the `.gem` is then written, with no transaction or
  lock held, to a content-addressed key `<registry-id>/rubygems/blobs/sha256/<sha256>`
  under the registry's storage prefix; a second short transaction turns the claim
  ready. A concurrent push of the same version is refused before it touches
  storage (409 with `Retry-After`); a failed write deletes the claim, and the gem
  row too when it has nothing else, so the name is not held by a failed attempt.
  A pending version is neither listed nor downloadable.
- Purging a registry deletes its gem and version rows (a purge hook) along with
  everything under its storage prefix.

## Current features

- Mirror: compact-index `versions`, `names` and `info/<gem>` live-proxy from the
  registry's own upstream with stale serving, cache-through `.gem` download with
  checksum verification, yank detection for cached gems, and refusal of reserved
  and ever-hosted names.
- Inbound auth (`withRubyGemsAuth`): HTTP Basic (Bundler), the raw
  `Authorization` header (`gem push`/`yank`, RubyGems' API-key convention) or a
  `Bearer` prefix; a 401 carries `WWW-Authenticate: Basic realm="kurra"`. See
  [auth.md](auth.md).
- Per-mirror outbound credential (a shared upstream credential), so a private gem
  source can be authenticated.
- Hosted: `gem push`, `gem yank`, the compact index with validators, ranges and
  `created_at`, and downloads with validators, HEAD and ranges, per registry;
  administrative removal with restore and purge, and the pending-claim reaper.

## Verified with real clients

The Go tests in `internal/rubygemshosted` run the real `gem` and `bundle`
(skipped when they are not installed) against a router served over HTTP, with an
isolated `HOME` and `GEM_HOME`, against both the in-memory and the Postgres
store: `gem build` and `gem push` of a gem and of one depending on it; `bundle
install` resolving both from the registry; a repeated push refused with
gem's text; a push to an unknown registry; a gem the registry does not have not
being fetched from rubygems.org; `gem yank` and a fresh install no longer finding
the version; Bundler revalidating its cached index (304 for a current copy, 206
ranges, a full refetch after a digest mismatch or a 416) across a new version and
a yank; Bundler's `--cooldown` holding back a freshly pushed version through
`created_at`; the messages `gem` prints for `gem owner` and for a yank of an
unknown or already removed version; a lockfile-pinned install failing after a
removal or a yank, working again after a restore, and failing for good after a
purge; and `gem install --source`, which with HEAD
answered on `/versions` takes the compact index and fails at the Marshal gemspec
`quick/Marshal.4.8/<gem>-<version>.gemspec.rz` (`bad response Not Found 404`). They
ran with Ruby 4.0.6 (RubyGems and Bundler 4.0.16); an install and an update
through the cached index also run in a `ruby:3.3-slim` container (Bundler 2.5.22),
which reads the `created_at` field without trouble.

## Missing features / known gaps

- `gem install --source https://.../rubygems/<slug>` does not work: the real
  `gem` reads each gem's specification through the Marshal route
  `quick/Marshal.4.8/...`, which kurra does not implement. Use Bundler.
- RubyGems has no unyank: the client cannot undo a yank. An administrator can
  restore a removed version within the retention period.
- The legacy Marshal formats and the bulk `api/v1/dependencies` endpoint are not
  implemented; only pre-compact-index clients need them.
- A mirror's `versions` document is fetched whole (about 24 MB for rubygems.org)
  rather than incrementally; kurra serves it to clients with ranges.
- Still unverified: Bundler's mirror configuration (`bundle config mirror.<url>`).
- Hosted registries have no name reservations or strict mode yet.
- A removal does not reach a project whose gems are already installed: Bundler
  uses an installed locked gem without asking the registry again.
- The hosted `versions` and `info` documents are built from the rows on every
  read, which for a very large registry costs a query each; they are not
  materialised.
