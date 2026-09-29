# RubyGems: data model

## Mirror

No RubyGems-specific table, same shape as [npm](../npm/data-model.md):
the only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"rubygems"` (`scheme` `raw`).

Cached `.gem` bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"rubygems", Path:<filename>}.CacheKey()`
(no Name/Version: the filename is not parsed).

## Self-hosted publish (enterprise-only)

Fixed upstream, so rows are scoped by tenant alone: no `upstream_id`.

```mermaid
erDiagram
    TENANTS ||--o{ RUBYGEMS_PACKAGES : owns
    RUBYGEMS_PACKAGES ||--o{ RUBYGEMS_PACKAGE_VERSIONS : has

    RUBYGEMS_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        text name "UNIQUE with tenant_id"
        timestamptz created_at
    }

    RUBYGEMS_PACKAGE_VERSIONS {
        uuid id PK
        uuid package_id FK
        text version
        text platform "ruby for pure-ruby gems; UNIQUE with package_id, version"
        jsonb dependencies "runtime deps only: [{name, requirements}]"
        text ruby_version "required_ruby_version, empty if unconstrained"
        text content_digest "sha256 of the .gem, computed by kurra"
        bigint size_bytes
        boolean yanked
        timestamptz created_at
    }
```

`.gem` bytes for published gems live in `storage.Store` under
`Ecosystem:"rubygems-published"`, keyed by content digest. The info and
versions documents are built from these rows on every read; nothing
about them is stored.
