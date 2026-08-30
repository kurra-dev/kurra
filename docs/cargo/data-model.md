# Cargo — data model

No Cargo-specific table — same shape as [npm](../npm/data-model.md): the
only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"cargo"`.

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "cargo"
        text upstream_id "empty — one fixed upstream"
        text scheme "raw — cargo's own unscoped Authorization convention"
        text username "unused for raw"
        bytea secret_encrypted "AES-256-GCM"
        timestamptz created_at
    }
```

Cached `.crate` bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"cargo", Name:<crate>, Version:<version>,
Path:<crate>-<version>.crate}.CacheKey()`.
