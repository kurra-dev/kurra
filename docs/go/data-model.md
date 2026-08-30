# Go modules — data model

No Go-modules-specific table — same shape as [npm](../npm/data-model.md):
the only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"go"`.

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "go"
        text upstream_id "empty — one fixed upstream"
        text scheme "bearer / basic / raw"
        text username "basic only"
        bytea secret_encrypted "AES-256-GCM"
        timestamptz created_at
    }
```

Cached bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"go", Name:<module path>,
Version:<version>, Path:"info"|"mod"|"zip"}.CacheKey()` — three separate
storage entries per version.
