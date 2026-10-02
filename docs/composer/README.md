# Composer

A pull-through cache for [Composer repositories](https://getcomposer.org/doc/05-repositories.md#composer):
Packagist itself, a private Packagist instance, or a Satis-generated
static repo, all of which speak the same protocol from different hosts.
`internal/registry/composer` + `internal/api/composer.go` implement it.

Like apt and unlike npm/PyPI/Maven/NuGet/Cargo/Go modules, Composer has
no single canonical upstream, so a *tenant* configures each upstream
explicitly (`internal/composerupstream`, `POST .../composer-upstreams`).
Dispatch is by a **URL path segment** on kurra's one shared listener
(`GET /composer/{upstream_slug}/...`): a Composer repository URL accepts
an arbitrary path prefix, so there is no OCI-style hostname claim. One
ordinary wildcard route on the existing gin engine, the slug resolved
like any other path segment.

What is structurally different from apt: a `p2` metadata document's
`dist.url` frequently points at a **third-party host** (GitHub, GitLab),
not at the Composer repository itself. kurra rewrites every `dist.url` to
its own signed, opaque `dist/{token}` route so a real client downloads
through kurra regardless (see [flows.md](flows.md)).

A tenant can also use kurra as the *origin* for its own packages, in the
open-source build (`api.Deps.ComposerHosted`). Unlike Go
modules/Terraform modules, there is no fixed mirror to shadow: an
upstream row carries a `kind` (`mirror` | `published`) and a `published`
row dispatches every request to the hosted handler instead of
proxying anything. Real Composer has no client push protocol (a private
repo is a document Satis/private Packagist regenerates from stored
packages), so, like Go modules, uploading is a plain admin endpoint:
`POST /api/v1/tenants/{tenant}/composer-upstreams/{upstream_id}/packages`
(multipart `version` + `zip`). An upload needs the hosted-registry
license (`entitlement.FeatureHostedRegistry`); reads of what was already
published never do. `internal/composerpackage` (store) and
`internal/composerhosted` (handler) implement it;
`api.ComposerHosted` is the router's interface to it.

**In this folder:** [flows.md](flows.md) · [data-model.md](data-model.md)
· [api.md](api.md) · [auth.md](auth.md).

## Current features

- `packages.json` and Packagist's "provider v2" per-package documents
  (`p2/{vendor}/{package}.json` and the `~dev` variant) are live-proxied
  through `cache.Gateway.FetchMetadataLive`: never durably cached, same
  mechanism apt's `InRelease` and Maven's `maven-metadata.xml` use.
- `packages.json` is rewritten: `metadata-url` is set to kurra's own
  `p2/%package%.json` route, and the v1 provider fields
  (`providers-url`, `provider-includes`, `providers-lazy-url`) are
  stripped. Modern Composer (2.x) only consults `metadata-url`.
- Every `dist.url` in a `p2` document (walked recursively, so
  Packagist's "minified" `composer/2.0` variant is covered) is rewritten
  to `{kurra}/composer/{slug}/dist/{token}`. The token is signed
  (`registry.EncodeOpaqueUpstreamURL`, purpose `composer-dist`), expires
  after 5 minutes, and embeds the issuing tenant id, which is
  cross-checked against the requesting principal.
- `dist/{token}` is cache-through. The cache key is the decoded real URL
  (not the token, which embeds an expiry), and the artifact carries no
  `UpstreamID`: the URL is already fully qualified.
- Multiple simultaneous tenant-configured upstreams via
  `internal/composerupstream`: admin CRUD
  (`POST`/`GET`/`DELETE /api/v1/tenants/{tenantID}/composer-upstreams`),
  a per-tenant count quota (`tenant.MaxUpstreams`, counted independently
  of OCI/Helm/apt), and validation on `upstream_base` (absolute http(s)
  URL, no embedded credentials, private-network hosts refused).
- A default `packagist` upstream (`https://repo.packagist.org`,
  `kind: mirror`) is seeded for every new tenant, and by `cmd/devseed`
  for the dev stack.
- Outbound credential, one per upstream row (`internal/credential`,
  `ecosystem:"composer"` + `upstream_id`), applied to the
  `packages.json`/`p2` fetch only (see [auth.md](auth.md)).
- HTTP Basic inbound auth (password = token), Composer's `auth.json`
  `http-basic` convention.
- Self-hosted publish for `kind: "published"` upstreams (uploads need the
  hosted-registry license). Requests dispatch to `ServePath`:
  - `packages.json` returns `{"packages":{},"metadata-url":...}` pointing
    at the same upstream's own `p2` route.
  - `p2/{vendor}/{package}[~dev].json` is built from stored version rows
    on every read: the uploaded `composer.json` with `version`,
    `version_normalized` and `dist` merged in.
  - `files/{vendor}/{package}/{version}.zip` serves the stored zip.
  - Versions are immutable once published: re-uploading the same version
    is a 409.
  - Upload requires the `composer_packages:write` permission (granted to
    the seeded `admin` and `member` roles) and
    `entitlement.FeaturePrivateRegistry`.

## Missing features / known gaps

- **Verified with real Composer 2** (`composer:2` image, 2026-09-29):
  `composer install` of `psr/log` through a mirror works with `http-basic`
  auth (`COMPOSER_AUTH`), the rewritten `dist.url` gets the same
  credentials (same host), and the dist is a cache hit on a second cold
  install; a published package installs by exact version too. Still
  unverified: a mirror of a private Packagist with a tenant credential.
- **No per-third-party-host rate limiting.** The `dist/{token}` fetch is
  rate-limited under the tenant's ordinary limits, but the real host
  (`api.github.com`, `codeload.github.com`, ...) is not tracked as its
  own upstream, so kurra cannot throttle itself against GitHub's limits.
- **GitHub unauthenticated rate limits apply.** Dist downloads from
  GitHub are deliberately uncredentialed (attaching the tenant's Composer
  credential to an unrelated host would hand it away), so a cold cache on
  a large `composer install` can hit GitHub's anonymous limits; cached
  archives are unaffected.
- **Composer 1.x is not supported**: the v1 provider fields are stripped.
- **`notify-batch` and `search` are left pointing at the upstream** in
  `packages.json`; they are not proxied. Real Composer therefore POSTs
  download stats directly to packagist.org; it still resolves and
  installs without them.
- **Live-proxied routes are credentialed but a rewrite failure degrades
  silently**: if a `packages.json`/`p2` body does not parse as JSON, the
  original bytes are relayed unmodified (its `dist.url` values then point
  at the real host, not kurra).
- **Publish gaps:**
  - No delete or yank of a published version: versions are immutable and
    there is no admin route to remove one.
  - `~dev` is served identically to the stable document (every uploaded
    version, regardless of stability); real Packagist splits dev branches
    into `~dev`.
  - `version_normalized` is computed (`1.0.0` -> `1.0.0.0`, `-beta2`/
    `-RC1`/`-patch` suffixes, `dev-branch` passthrough, `N.x-dev`); an
    uploaded version that can't be normalized is a 400.
  - No `shasum` is emitted in `dist`: kurra only computes a sha256, and a
    wrong sha1 would fail every download where an absent key just skips
    verification.
  - `packages.json` for a published upstream lists no packages inline and
    exposes no `list`/search endpoint.
  - Only a package zip is accepted, with `composer.json` at the root or
    one directory deep; no VCS or `composer archive` integration.
