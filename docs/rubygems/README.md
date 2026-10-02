# RubyGems

A pull-through cache implementing [RubyGems' compact index
protocol](https://guides.rubygems.org/rubygems-org-compact-index-api/)
in front of `rubygems.org`. `internal/registry/rubygems` fetches `.gem`
files and live-proxies the index documents; `internal/api/rubygems.go`
owns the routes. Unlike PyPI, `rubygems.org` serves metadata and `.gem`
files from the same host, so there is a single fixed upstream, same
shape as npm.

Only the compact index (`versions`, `info/<gem>`) and `.gem` downloads
are implemented. Neither index document embeds a URL (a client derives a
`.gem`'s location itself from the fixed `gems/<name>-<version>[-<platform>].gem`
convention), so, unlike Composer, nothing is ever rewritten.
`GET /rubygems/versions` and `GET /rubygems/info/{name}` are live-proxied
through `cache.Gateway.FetchMetadataLive` (credentialed, rate-limited,
coalesced); `GET /rubygems/gems/{filename}` is cache-through. The
`.gem` filename is deliberately not parsed into a name and version: a
platform suffix can contain hyphens (`x86_64-linux`,
`universal-darwin-20`), so there is no safe split, and
`registry.Artifact.Path` alone already identifies the file.

A tenant can also use kurra as the *origin* for its own gems: an
**enterprise-only capability** (`api.Deps.RubyGemsPublish`), same split
Cargo's publish support makes. `info/{name}` and `.gem` downloads check
a tenant's own pushed gem first and fall through to the mirror if
nothing has been pushed by that name. The global `versions` file can't
be shadow-checked per name, so it is merge-appended instead (see
[flows.md](flows.md)). `gem push`, `gem yank` and `gem yank --undo` are
real. `api.RubyGemsPublishExtension` is the extension-point seam this
plugs into.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- Compact-index `versions` and `info/<gem>` live-proxy, cache-through
  `.gem` download: same coalescing/fetch-mode/credential support every
  fixed-upstream ecosystem gets. The `info` route runs the reputation
  gate; `versions` does not (no single package name to check). A
  not-yet-cached `.gem` is verified against its `info` line's `checksum:`
  (sha256) before it is stored or served: a mismatch is 502 and nothing is
  cached; a gem with no checksum on its line is cached as before.
- Inbound auth (`withRubyGemsAuth`): HTTP Basic (bundler) or the raw
  `Authorization` header (`gem push`/`yank`, RubyGems' API-key convention).
- Per-tenant outbound credential, so a private gem source can be
  authenticated.
- **Enterprise-only:** self-hosted publish: a tenant's own gems, kurra
  as origin rather than a mirror, including `push`/`yank`/`unyank`. See
  `enterprise/rubygemspublish`.

## SLSA/in-toto build provenance

No native hook: `gem push` uploads a bare `.gem` with no attestation
attachment. The generic fallback API (`POST/GET
/api/v1/tenants/{tenant_id}/artifacts/provenance`: see
`docs/npm/README.md`) still works against a self-published gem today;
nothing populates it automatically yet.

## Missing features / known gaps

- **Verified with real clients** (bundler 2.x / gem 3.5, `ruby:3.3-slim`,
  2026-09-29): `bundle install` through the mirror (compact index + `.gem`,
  cache hit on a second cold install); `gem push --host` and `gem yank
  --host` against a published upstream; bundler resolves a published gem
  and its `rake` dependency (from the mirror) through one source, thanks to
  the `versions` merge; after a yank a fresh bundler can no longer install
  it. Bundler is the supported install path.
- **`gem install --source https://.../rubygems` does not work**: the real
  `gem` uses the legacy Marshal `specs.4.8.gz` index, which kurra doesn't
  implement (404). Use bundler.
- Current `gem` has no un-yank command, so `PUT /api/v1/gems/unyank` has no
  real client; the endpoint exists but is exercised only by curl/tests.
- Still unverified: bundler mirror config (`bundle config mirror.<url>`).
- The legacy Marshal formats (`quick/Marshal.4.8/*.gemspec.rz`) and the
  bulk `api/v1/dependencies` endpoint are not implemented. They are
  Ruby Marshal binary, and there is no Go encoder here; only pre-compact-
  index clients need them.
- No `Range`/incremental support: `versions` is fetched whole every
  time, so bundler's incremental append-fetch degrades to a full
  download.
- The `versions` route skips the reputation gate (it is one global
  document with no package name to check).
- Single fixed upstream: no per-tenant private-registry hostname.
- **Self-hosted publish gaps:** no owners/API-key endpoints
  (`gem owner`, `gem signin` key management); legacy Marshal quick-specs
  aren't served for published gems either; if a tenant pushes a gem
  whose name exists on `rubygems.org`, the tenant's gem *replaces* the
  mirror gem for that tenant (info, versions lines and downloads), which
  is a dependency-confusion surface to keep in mind; only runtime
  dependencies are indexed.
