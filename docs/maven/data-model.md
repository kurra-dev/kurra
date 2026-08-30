# Maven — data model

No Maven-specific table — same shape as [npm](../npm/data-model.md): the
only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"maven"`.

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "maven"
        text upstream_id "empty — one fixed upstream"
        text scheme "basic — settings.xml <server> convention"
        text username "the settings.xml username, arbitrary"
        bytea secret_encrypted "AES-256-GCM"
        timestamptz created_at
    }
```

Cached bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"maven", Name:<groupId:artifactId>,
Version:<version>, Path:<full Maven-2-layout path>}.CacheKey()` — `Path`
is the full repo-relative path, not just a filename, since that's already
what `Fetch` needs to request upstream verbatim.
