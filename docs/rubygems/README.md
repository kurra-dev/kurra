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

| Kind     | What it does                                                                                                                                                                                                |
| -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mirror` | Caches the gem source its `upstream_url` names. `internal/registry/rubygems` fetches `.gem` files and live-proxies the index documents; `internal/api/rubygems.go` and `rubygems_mirror.go` own the routes. |
| `hosted` | kurra is the origin. Gems are pushed to it with `gem push` and served from it by `internal/rubygemshosted`; a miss is a 404 and never a fetch from rubygems.org.                                            |

Create a hosted registry with the registries admin API
(`POST /api/v1/tenants/{tenant}/registries`, `{"ecosystem":"rubygems",
"kind":"hosted","slug":"main"}`); its slug is permanent. Every request is
authenticated, then resolved to the tenant's registry with that slug: an unknown
or removed slug is a 404 (plain text, `registry not found`), and the old
unprefixed `/rubygems/versions` style paths no longer exist. A write to a mirror
is a 405.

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

The cache's own checks (the minimum release age, name reputation, the signature
and attestation policies, a scoped exception) judge a file by its package, so the
download is given its gem name before they run. A file name that only one gem
name can start gives it. When more than one can (`a-1-2.0.gem`), the compact
index says which gem lists the file; a file that no gem lists is a 404, not
judged under a guess.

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
  and a token without `rubygems:delete` (which `rubygems:publish` does not
  imply) a 403. See [Removal](#removal).
- The compact index is built from the stored rows. `info/<gem>` is built on
  every read. `versions` and `names` are built together, from one cursor over
  the registry's versions (one gem held in memory at a time), and kept in memory
  under the registry's generation, a counter every push, removal, restore and
  purge moves forward in its own transaction; a read checks the generation (one
  indexed row) and rebuilds only when it moved, so a change shows on the next
  read on every replica. Concurrent reads of a stale document share one rebuild.
  The kept documents (and their gzip form) are bounded to 32 MiB per process,
  least recently used out first; a document over 8 MiB is built for each read
  and not kept. `versions`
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
  the successes and `hosted.refused` for each refusal (missing permission,
  invalid gem, a version that exists, was removed or is being pushed, an unknown
  version, an unsupported operation). The `rubygems:publish` permission (or
  `rubygems:delete` for a yank) is checked in the handler, so a refused attempt
  is recorded too; a mirror answers 403 for a token without the permission the
  request needs and 405 for one with it.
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
gem name in any letter case and the version in any spelling of the release.
| Call | Permission | Effect |
| --- | --- | --- |
| `DELETE .../{name}/{version}[?platform=]` | `rubygems:delete` | Removes one published version, as `gem yank` does. |
| `DELETE .../{name}` | `rubygems:delete` | Removes every published version of the gem, on every platform. |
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

### Namespace and trust

RubyGems has no namespaces, so a hosted registry reserves exact gem names (or
globs such as `acme-*`) instead. Names compare case-insensitively, and `-` and
`_` are different characters: a reservation of `Foo_Bar` covers `foo_bar` and
`FOO_BAR` but not `foo-bar`. Organization-wide reservations are unique across
the organisation: no two hosted registries of one organisation may reserve
overlapping names (a tenant admin's reservation binds only its own tenant).
They are managed with the shared reservation routes (see
[api.md](api.md#namespace-admin-api)).

**Strict mode.** It is on by default for a hosted registry: a push whose gem
name no reservation of the registry covers is refused with `403`, and turning it
off (`PATCH` the registry with `"strict_mode": false`)
admits every name. The check runs after the whole `.gem` has been read and
validated, so `gem` is still listening when the answer arrives. `gem` prints the
registry's plain-text message:

```
Pushing gem to http://127.0.0.1:64129/rubygems/main...
no reservation of this registry covers the gem "kurra-ns-demo", and the registry is in strict mode: a user with the registries:admin permission must reserve the name on the registry, or turn strict mode off. Nothing was pushed.
```

**The ever-hosted record.** Once a version is stored, the gem's name is written
to the tenant's ever-hosted record, and the tenant's RubyGems mirrors answer
`403` for that name from then on: its `info` document, its downloads (copies
cached earlier included) and its line in `versions` and `names` (see
[Reserved names](#reserved-names)). The record is written after the version is
ready, not as part of its claim: it is another store, and a failed push must not
leave a name behind. Recording is idempotent and is tried three times; if it
still fails the push stands (the gem is already served) and
`ever_hosted.record_failed` is audited, and the next push of the name, a refused
duplicate included, records it. The same name in two hosted registries of a
tenant is held once, against the registry that pushed it first.

**The public-name guardrail.** Pushing, or reserving, a name that a mirror
already serves would make every mirror of the tenant refuse that public gem,
which is rarely intended. So before the first push of a name that is not yet in
the ever-hosted record, and before an exact-name reservation, kurra asks every
RubyGems mirror of the tenant for the gem's compact-index document
(`GET <upstream>/info/<name>`) with the mirror's own credential, through the same
SSRF-guarded client, per-upstream rate limit and backoff as a mirror fetch, with
a 5 second limit and a bounded read. The upstream looks a gem up by its exact
spelling, so a push asks for the name as pushed and, when that differs, in
lowercase; a reservation, which carries no spelling, asks for the lowercase
name. Mirrors that share an upstream and a credential are asked once.

- `info/<name>` exists (`200`): the push is refused with `409`, naming the mirror
  and the override needed:

  ```
  Pushing gem to http://127.0.0.1:64129/rubygems/main...
  the name "kurra-ns-demo" is already public: the mirror rubygems serves it, and a hosted registry would make every mirror of this tenant refuse it; a user with the registries:admin permission must record a shadow_public_override for the name first. Nothing was pushed.
  ```

- `404`, `410` or `451` from every upstream: the name is not public and the push
  goes ahead.
- An upstream that cannot answer (an error, a timeout, a throttling window, any
  other status): kurra's own records of the mirror decide, which are an `info`
  document it fetched earlier (held in memory) or a `.gem` it cached. A record
  refuses like a found name (the message says the cache holds a record); with no
  record the push **fails open**, goes ahead and audits
  `guardrail.probe_unavailable`. A cached file named `<name>-<digit>...` counts as
  a record of `<name>`, so a gem whose own name continues with a number can read as
  a version of the shorter name; this matters only when the upstream could not be
  asked.
- A glob reservation is not probed, since there is no exact name to ask for; it
  only warns (`guardrail.public_prefix`) that the mirrors will refuse everything
  it covers.

A user with `registries:admin` accepts the shadowing with
`PUT /api/v1/tenants/{tenant_id}/shadow-overrides` (or
`"shadow_public_override": true` on the exact-name reservation): it records who
and when, is audited, is per tenant and name, and a name with an override is not
probed. Once such a gem is pushed the mirrors refuse the public one.

**Releasing a name.** `DELETE .../ever-hosted?ecosystem=rubygems&name=<gem>`
removes a name from the record so the mirrors may serve the public gem again,
when every version of it is purged in every hosted registry of the tenant (or
with `confirm=true`). It is audited. A
reservation that still covers the name keeps the mirrors refusing it.

What `bundle install` prints when a Gemfile asks the tenant's mirror for a name
the tenant hosts: the mirror's `versions` document no longer lists the gem, so
Bundler stops before asking for its `info` document; a direct request for the
document or the `.gem` is the `403` with the reason.

```
Fetching gem metadata from http://127.0.0.1:64224/rubygems/rubygems/.
Could not find gem 'kurra-ns-demo (= 0.1.0)' in rubygems repository
http://x:kurra_test@127.0.0.1:64224/rubygems/rubygems/ or installed locally.
```

### Pending claims

A push that dies between its claim and its finish leaves a `pending` version row
that answers `409` with `Retry-After` for that version. A periodic job
(`internal/pendingreaper`, a River job) deletes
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
- **A download file name belongs to one version.** A gem is downloaded as
  `<name>-<version>[-<platform>].gem` and the download route carries nothing
  else, but names, versions and platforms may all contain `-`: `foo-1` 2.0 and
  `foo` 1-2.0 are both `foo-1-2.0.gem`. A push whose file name another version of
  the registry already uses, in any state (a yanked or purged version keeps its
  name for good) and compared ignoring case, is refused with 409.
- **Publish order.** A short transaction creates the gem row and inserts the
  version as a _pending_ claim; the `.gem` is then written, with no transaction or
  lock held, to a content-addressed key `<registry-id>/rubygems/blobs/sha256/<sha256>`
  under the registry's storage prefix; a second short transaction turns the claim
  ready. A concurrent push of the same version is refused before it touches
  storage (409 with `Retry-After`); a failed write deletes the claim, and the gem
  row too when it has nothing else, so the name is not held by a failed attempt.
  A pending version is neither listed nor downloadable.
- Purging a registry deletes its gem and version rows (a purge hook) along with
  everything under its storage prefix.

## Delivery mode

A registry's `delivery_mode` setting (`proxy` or `redirect`) decides how gem
bytes reach clients, for mirrors and hosted registries. The default is `proxy`:
kurra streams every byte. See [Delivery mode](../delivery-mode.md) for the
setting, inheritance from the tenant and the `delivery` object in registry
responses.

With `redirect`:

- **Redirected:** a `GET` of `/rubygems/<slug>/gems/<file>.gem` of at least
  `KURRA_REDIRECT_MIN_BYTES` that is cached (mirror) or pushed (hosted) is a
  `307` to a presigned URL on the tenant's bucket.
- **Always streamed through kurra:** the compact index (`versions`, `names`,
  `info/<gem>`), the legacy specs routes, every `HEAD`, small gems, and
  everything when the tenant's store cannot presign.
- **Mirror misses:** a miss in `cache_first` mode is fetched, checked against
  the info checksum, stored and then redirected like a hit. In `direct` mode the
  miss streams to the client.
- An unauthenticated request is `401` and a reserved or ever-hosted gem is
  `403`, never a redirect.

Clients must reach the bucket's public endpoint over https (see
[Object storage](../storage.md)), and a corporate egress allowlist must allow
that host. If clients cannot reach the bucket, keep `proxy`.

Integrity: the compact index still comes from kurra and carries each version's
`checksum:` (sha256), which Bundler checks against the downloaded gem, so a gem
changed in the bucket is refused. Redirected bytes are metered as
`bytes_redirected`, streamed bytes as `bytes_served`.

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
  administrative removal with restore and purge, the pending-claim reaper,
  strict mode, the ever-hosted record that feeds the mirrors' deny list, the
  public-name guardrail with admin overrides, and release of names.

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
purge; strict mode, the public-name guardrail and an override through `gem push`,
and the mirror refusing a name the tenant hosts to `bundle install`; and `gem
install --source`, which with HEAD
answered on `/versions` takes the compact index and fails at the Marshal gemspec
`quick/Marshal.4.8/<gem>-<version>.gemspec.rz` (`bad response Not Found 404`). They
ran with Ruby 4.0.6 (RubyGems and Bundler 4.0.16); an install and an update
through the cached index also run in a `ruby:3.3-slim` container (Bundler 2.5.22),
which reads the `created_at` field without trouble.

The real-client matrix (`make test-clients-run E=rubygems`,
`tests/scripts/matrix/rubygems.sh`) runs `gem` and Bundler 2.5 in containers
against the full stack: two hosted registries and two mirrors, with and without
an upstream credential, covering push, `bundle install` and `bundle lock` with
the registry address in the lockfile, a pinned install on a clean cache,
duplicate pushes, strict mode, yank and administrator removal with restore, the
same name in two hosted registries, the `403` on a mirror for a hosted name and
the oversize push limit.

## Minimum release age

An Enterprise organization or tenant can require that a version has been published for a number of days before kurra serves it.
For RubyGems, the publish time is the `created_at` of the compact-index line. The `info/<gem>` files list every version as the
upstream does, so a request for a too-new gem is refused with `451` and a message that names the policy and the age it requires.
`gem` and `bundle` print only the status, not the message. Gems already installed locally stay usable.
See [Minimum release age](../minimum-release-age/README.md) for the settings and how organization and tenant values combine.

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
- The public-name check asks `info/<name>` in the spelling pushed and in
  lowercase. A reservation carries no spelling, so a public gem whose name has
  capitals (the upstream looks gems up case-sensitively) is not found by a
  reservation of its lowercase name; a push of it in its own spelling is.
- A compact-index source that does not serve `info/<name>` (some private gem
  servers) answers 404 for every name, so the probe finds nothing there.
- `gem push` has no channel for warnings: a hosted gem that depends on a gem the
  tenant's mirrors refuse is not reported at push time.
- A removal does not reach a project whose gems are already installed: Bundler
  uses an installed locked gem without asking the registry again.
- The hosted `info` documents are built from the rows on every read, a query
  bounded by the gem. `versions` and `names` are rebuilt after each write to
  the registry rather than on each read, and are not stored in the database.

## Control coverage

<!-- controlcoverage:begin -->

Generated from `internal/controlcoverage`. Change that table, not this text.

A **mirror** caches an upstream registry, and kurra checks what the upstream publishes.

| Control             | Coverage  | Needs           | Detail                                                                                                                                                                                                                  |
| ------------------- | --------- | --------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Name reputation     | ● Covered |                 |                                                                                                                                                                                                                         |
| Minimum release age | ● Covered |                 |                                                                                                                                                                                                                         |
| Advisory blocking   | ● Covered |                 |                                                                                                                                                                                                                         |
| License policy      | ● Covered |                 | From the public registry's licenses, normalized to SPDX by deps.dev.                                                                                                                                                    |
| Registry signature  | ✕ Gap     |                 | Package signature: a gem can carry its author's signature (gem cert), which Kurra does not check; RubyGems' guide notes it is rarely used, as there is no chain of trust. RubyGems.org publishes no registry signature. |
| Build attestation   | ● Covered | Public upstream | Sigstore attestation, for packages from the public registry.                                                                                                                                                            |
| Digest check        | ● Covered |                 | The SHA-256 of each file in the compact index.                                                                                                                                                                          |

### Hosted registry

A hosted registry checks these when a file is published, against the keys registered on that registry. The tenant's registry signature and build attestation policies govern mirrors only, and do not apply to a pull from a hosted registry.

| Control            | Coverage | Needs | Detail                                                                                              |
| ------------------ | -------- | ----- | --------------------------------------------------------------------------------------------------- |
| Registry signature | ✕ Gap    |       | A gem can carry its author's signature (gem cert), which a hosted registry does not check.          |
| Build attestation  | ✕ Gap    |       | `gem push --attestation` sends Sigstore bundles with a gem; a hosted registry does not verify them. |

● covered, ○ partial, ✕ gap (the ecosystem offers it and kurra does not use it), — not offered (the ecosystem has no such mechanism). The [full legend](../gateway/controls.md#which-ecosystems-each-control-covers) also explains mirrors, hosted registries, the kinds of signature and the Needs column.

<!-- controlcoverage:end -->
