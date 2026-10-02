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

- `packages.json` and Packagist's "provider v2" per-package documents
  (`p2/{vendor}/{package}.json` and the `~dev` variant) are live-proxied
  through `cache.Gateway.FetchMetadataLive`: never durably cached, the same
  mechanism apt's `InRelease` and Maven's `maven-metadata.xml` use.
- `packages.json` is rewritten: `metadata-url` is set to the registry's own
  `p2/%package%.json` route, the security-advisory `api-url` to the registry's
  own advisory route, and the v1 provider fields (`providers-url`,
  `provider-includes`, `providers-lazy-url`) are stripped. Modern Composer (2.x)
  only consults `metadata-url`.
- Every `dist.url` in a `p2` document (walked recursively, so Packagist's
  "minified" `composer/2.0` variant is covered) is rewritten to
  `{kurra}/composer/{slug}/dist/{token}`. The token is signed
  (`registry.EncodeOpaqueUpstreamURL`, purpose `composer-dist`), expires after 5
  minutes, and embeds the issuing tenant id, which is cross-checked against the
  requesting principal. A `p2` document is a `502` when it cannot be rewritten,
  never relayed as it came.
- `dist/{token}` is cache-through. The cache key is the decoded real URL (not
  the token, which embeds an expiry), scoped to the registry so two mirrors never
  share an entry.
- The security-advisory API (`api/security-advisories`) is served by kurra:
  Composer sends every required name to it, so the tenant's hosted package names
  are dropped, answered with no advisories, before the rest are forwarded to the
  upstream's own advisory API.
- A mirror's upstream URL is validated when the registry is written (private
  networks refused unless the organization allowed them) and again at dial time.
- A mirror may reference a shared upstream credential
  (`upstream_credential_id`), applied to the `packages.json`/`p2` fetch and to
  an advisory request made to the registry's own host, never to a dist download:
  a dist URL often names GitHub or GitLab.

## Hosted registries

Composer has no client push protocol (a private repository is a document
Satis or private Packagist regenerates from stored packages), so uploading is an
admin API route: `POST
/api/v1/tenants/{tenant_id}/registries/{registry_id}/composer-packages`, a
multipart form with `version` and the package source `zip`. The upload needs
the `composer_packages:write` permission and the hosted-registry license (`403`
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

A version is immutable: uploading a version that exists answers `409`, whatever
its bytes or its spelling, branch versions included. The version row is a claim
made before the zip is written, so a concurrent upload of the same version is
refused before it touches storage (`409`, with `Retry-After` while the claim is
held), a failed write releases the claim, and one winner's bytes are the only
ones ever served. A version that was removed earlier is never uploaded again
(`409`): lock files may pin it.

The zip is stored at `<registry-id>/composer/blobs/sha256/<digest>` under the
registry's storage prefix, so removing the registry deletes it with the rest.
Documents come from the database; the zip is streamed from storage. A storage
failure on a download is a `502`, never a `404` that would let Composer ask the
next repository.

Served from `/composer/<slug>/`:

- `packages.json`: `{"packages":{},"metadata-url":".../p2/%package%.json"}`.
  The URL is built on `KURRA_BASE_URL` and the registry's prefix, never on the
  request's `Host`. No package list is inlined.
- `p2/{vendor}/{package}.json`: the tagged versions, as on Packagist. Each entry
  is the package's own `composer.json` with `name`, `version`,
  `version_normalized`, `time` (the upload time) and `dist` merged over it:
  `{"type":"zip","url":".../files/{vendor}/{package}/{version}.zip","shasum":"<sha1>"}`.
  A `source` in the uploaded manifest is dropped, because kurra serves only the
  zip. Composer verifies the shasum on download.
- `p2/{vendor}/{package}~dev.json`: the branch versions (`dev-*`, `N.x-dev`,
  `X.Y.Z-dev`). Either document with no version in it is a `404`, which Composer
  reads as "none".
- `files/{vendor}/{package}/{version}.zip`: the stored zip.

A package or version the registry does not hold is a `404` that never reaches an
upstream.

## Missing features / known gaps

- **Verified with real Composer 2** (`composer:2` image): a hosted registry
  resolves the highest stable version of a requirement, installs it with the
  dist shasum verified and its package files extracted, installs a branch version
  from the `~dev` document, refuses a wrong token (`401`), and fails cleanly on a
  package it does not have and on an unknown registry. A mirror of Packagist's
  `psr/log` installs and the dist is a cache hit on a second cold install. Still
  unverified: a mirror of a private Packagist with a credential.
- **Removal is not done here.** There is no admin route to remove, restore or
  purge a published version yet, and a published version cannot be replaced, a
  branch version included; to change a branch, upload it as a new version.
- **No reservations or strict mode yet**: any `vendor/name` can be uploaded to a
  hosted registry, and a mirror does not refuse the names a hosted registry has
  published (the advisory route does drop them).
- **No `ETag`/`Last-Modified` or `HEAD`/`Range`** on the hosted documents and
  zips.
- **No per-third-party-host rate limiting.** The `dist/{token}` fetch is
  rate-limited under the tenant's ordinary limits, but the real host
  (`api.github.com`, `codeload.github.com`, ...) is not tracked as its own
  upstream, so kurra cannot throttle itself against GitHub's limits.
- **GitHub unauthenticated rate limits apply.** Dist downloads from GitHub are
  deliberately uncredentialed, so a cold cache on a large `composer install` can
  hit GitHub's anonymous limits; cached archives are unaffected.
- **Composer 1.x is not supported**: the v1 provider fields are stripped.
- **`notify-batch` and `search` are left pointing at the upstream** in a
  mirror's `packages.json`; they are not proxied. Real Composer therefore POSTs
  download stats directly to packagist.org; it still resolves and installs
  without them.
- **The tenant "composer upstream" rows are not used any more.** A mirror is
  served from its registry; `POST .../composer-upstreams` still exists and
  refuses `kind: "published"`, but no row of that table answers a request.
- Only a package zip is accepted; there is no VCS or `composer archive`
  integration, and `packages.json` exposes no `list` or search endpoint.
