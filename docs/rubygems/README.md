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
feature. Reading, yanking and un-yanking never do, so an organization whose
license lapses keeps serving and can still take a version out of service.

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
unfiltered document it is the value rubygems.org itself sends. A matching
`If-None-Match` is a 304 and `Range` is ignored (200 with the whole document).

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
- **`gem yank`** and `PUT .../api/v1/gems/unyank` flip a flag on one version and
  platform. A yanked version leaves `info`, gets a `-` prefix in `versions` and
  its `.gem` answers 404.
- The compact index is built from the stored rows on every read. `versions`
  carries a `created_at` header and, per gem, its versions and the md5 of its
  `info` document. Every document has an `ETag` that is the quoted md5 of its
  body, which is what Bundler checks a download against, and answers
  `If-None-Match` with 304. `Range` requests are answered with the whole document
  (a yank removes a line, so a client's cached prefix may not be a prefix any
  more).
- No `owners`, `api/v1/api_key` or other management endpoints, and no build
  provenance hook (`gem push` uploads a bare `.gem`).
- Only runtime dependencies are indexed, and `required_rubygems_version` is not.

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
- Inbound auth (`withRubyGemsAuth`): HTTP Basic (Bundler) or the raw
  `Authorization` header (`gem push`/`yank`, RubyGems' API-key convention).
- Per-mirror outbound credential (a shared upstream credential), so a private gem
  source can be authenticated.
- Hosted: `gem push`, `gem yank`, un-yank, the compact index, and downloads, per
  registry.

## Verified with real clients

The Go tests in `internal/rubygemshosted` run the real `gem` and `bundle`
(skipped when they are not installed) against a router served over HTTP, with an
isolated `HOME` and `GEM_HOME`, against both the in-memory and the Postgres
store: `gem build` and `gem push` of a gem and of one depending on it; `bundle
install` resolving both from the registry; a repeated push refused with
gem's text; a push to an unknown registry; a gem the registry does not have not
being fetched from rubygems.org; `gem yank` and a fresh install no longer finding
the version; Bundler's cached index surviving a new version and a yank; and
`gem install --source` failing at `specs.4.8.gz`. They ran with Ruby 4.0.6
(RubyGems and Bundler 4.0.16); the same push, install and yank were also run in a
`ruby:3.3-slim` container (Bundler 2.5.22).

## Missing features / known gaps

- `gem install --source https://.../rubygems/<slug>` does not work: the real
  `gem` reads the legacy Marshal `specs.4.8.gz` index, which kurra does not
  implement. Use Bundler.
- Current `gem` has no un-yank command, so `PUT /api/v1/gems/unyank` has no real
  client; it is exercised by tests only.
- The legacy Marshal formats and the bulk `api/v1/dependencies` endpoint are not
  implemented; only pre-compact-index clients need them.
- A mirror's `versions` document is fetched whole (about 24 MB for rubygems.org)
  rather than incrementally, and `Range` requests are answered with the whole
  document.
- Still unverified: Bundler's mirror configuration (`bundle config mirror.<url>`).
- Hosted registries have no administrative removal, restore or purge of a gem,
  no name reservations or strict mode, and no pending-claim reaper yet: a push
  that crashed mid-write leaves a pending version that is neither served nor
  pushable again until it is removed from the database.
