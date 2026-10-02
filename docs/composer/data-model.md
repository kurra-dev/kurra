# Composer: data model

```mermaid
erDiagram
    TENANTS ||--o{ COMPOSER_UPSTREAMS : owns
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure, per upstream"
    COMPOSER_UPSTREAMS ||--o{ COMPOSER_PACKAGES : "published kind only"
    COMPOSER_PACKAGES ||--o{ COMPOSER_PACKAGE_VERSIONS : has

    COMPOSER_UPSTREAMS {
        uuid id PK
        uuid tenant_id FK
        text name
        text slug UK "unique per tenant, not global — matched against the request path"
        text upstream_base "e.g. https://repo.packagist.org; unused for published"
        text kind "mirror (default) or published, CHECK-constrained"
        timestamptz created_at
    }
    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "composer"
        text upstream_id "scoped to one composer_upstreams row"
        text scheme "bearer / basic / raw"
        bytea secret_encrypted "AES-256-GCM"
    }
    COMPOSER_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid upstream_id FK "real FK, ON DELETE CASCADE"
        text vendor "UK with upstream_id, name"
        text name
        timestamptz created_at
        timestamptz updated_at
    }
    COMPOSER_PACKAGE_VERSIONS {
        uuid id PK
        uuid package_id FK
        text version "UK with package_id — immutable"
        jsonb composer_json "the uploaded composer.json, parsed at upload"
        text content_digest "sha256 of the zip"
        bigint size_bytes
        timestamptz created_at
    }
```

`composer_upstreams` is a separate table/package
(`internal/composerupstream`) from `oci_upstreams` and `apt_upstreams`,
not a generalization of either. Like `apt_upstreams` it has no
`registry_hostname_claims` row (dispatch is by path slug, so a plain
`UNIQUE (tenant_id, slug)` suffices). It was deliberately not merged into
a shared path-addressed upstream package on a sample of two.

`kind` was added by a follow-up migration (`DEFAULT 'mirror'`, so every
pre-existing row backfilled to a mirror).

`upstream_credentials.upstream_id` is polymorphic across
`oci_upstreams`/`apt_upstreams`/`composer_upstreams`/`rpm_upstreams` with
no DB-level FK; integrity is enforced at the application layer, and the
delete handler removes the credential explicitly. By contrast,
`composer_packages.upstream_id` only ever points at one table, so it gets
a real FK: deleting a `published` upstream cascades to its packages and
versions (the stored zip blobs are not removed).

The `composer_packages`/`composer_package_versions` tables are populated
by the admin upload, which needs the hosted-registry license; the
migration is `IF NOT EXISTS`, so databases that already have the tables
keep working.

## Cached and stored bytes

- **Mirror dist archives** live in `storage.Store`, keyed by
  `registry.Artifact{Ecosystem:"composer", Path:<decoded real dist URL>}.CacheKey()`.
  `UpstreamID`, `Name` and `Version` are deliberately empty: the URL is
  fully qualified and globally unique, and two tenants (or upstreams)
  fetching the same GitHub archive share one entry. The signed token is
  never part of the key (its embedded expiry would defeat caching).
- **Published zips** are stored via `Gateway.PutDirect` under
  `registry.Artifact{Ecosystem:"composer-published", UpstreamID, Name:"vendor/name", Version, Path:"zip"}`.
  The separate ecosystem label keeps them apart from mirror dist entries
  and from usage of the mirror.
- `packages.json`/`p2` for a mirror are never durably cached
  (`FetchMetadataLive`'s in-memory ETag cache only saves upstream
  bandwidth); for a published upstream they are built from DB rows on
  every read.
- Rate limiting keys off the real resolved host
  (`Adapter.UpstreamHost()`), not the shared `"composer"` label.
