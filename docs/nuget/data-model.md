# NuGet: data model

A mirror's only per-tenant state is a generic outbound-credential row keyed by
tenant + `ecosystem:"nuget"`, as for [npm](../npm/data-model.md). A hosted
registry owns packages and versions, both scoped by tenant and registry.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ NUGET_PACKAGES : "hosted registry has"
    NUGET_PACKAGES ||--o{ NUGET_PACKAGE_VERSIONS : has
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    NUGET_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text package_key "lowercase id; UNIQUE with registry_id"
        text display_id "spelling of the first push"
    }

    NUGET_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "as the nuspec spells it"
        text version_key "canonical, lowercase; UNIQUE with package_id"
        bool is_semver2
        bool listed
        text nuspec_xml "the pushed nuspec"
        jsonb metadata "authors, description, tags, dependency groups, ..."
        text content_digest "sha256 hex of the .nupkg = blob key"
        text package_hash "sha512 base64"
        bigint size_bytes
        text state "pending, ready, removed, purged"
        timestamptz pending_since "set while pending"
    }

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "nuget"
        text scheme "bearer / basic / raw"
        bytea secret_encrypted "AES-256-GCM"
    }
```

A version row is the claim on its canonical version while a push is pending;
reads (flat container, registration, search) see only `ready` rows. A package row
with no ready version is not found. Removal states (`removed`, `purged`) block a
new push of the version, in any spelling, through the row and through the
permanent record in `registry_tombstones` (keyed on the canonical id and
version).

Package bytes live in `storage.Store` at
`<registry-id>/nuget/blobs/sha256/<content_digest>`, under the registry's storage
prefix, so removing a registry deletes them with one prefix delete and the same
bytes pushed to two registries are two objects. A mirror's cached bytes are keyed
by `registry.Artifact{Ecosystem:"nuget", Name:<id, lowercased>,
Version:<version>, Path:<version>/<filename>}.CacheKey()`.
