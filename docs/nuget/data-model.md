# NuGet — data model

No NuGet-specific table — same shape as [npm](../npm/data-model.md): the
only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"nuget"`.

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "nuget"
        text upstream_id "empty — one fixed upstream"
        text scheme "bearer / basic / raw"
        text username "basic only"
        bytea secret_encrypted "AES-256-GCM"
        timestamptz created_at
    }
```

Cached package bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"nuget", Name:<id, lowercased>,
Version:<version>, Path:<version>/<filename>}.CacheKey()`.
