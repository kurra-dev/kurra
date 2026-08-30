# npm — data model

No npm-specific table. The only per-tenant state is the generic outbound
credential row (`internal/credential`), keyed by tenant + ecosystem name
— npm has one fixed upstream, so there's no per-upstream row to scope it
to the way Docker/Helm need.

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "npm"
        text upstream_id "empty — one fixed upstream"
        text scheme "bearer / basic / raw"
        text username "basic only"
        bytea secret_encrypted "AES-256-GCM, decrypted only by GetCredential"
        timestamptz created_at
    }
```

Cached tarball bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"npm", Name, Version:"", Path:<tarball
filename>}.CacheKey()` — a plain content path, not a DB row (npm has no
`Version` field set on `Artifact` today; the tarball filename in `Path`
already encodes it).
