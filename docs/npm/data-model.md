# npm — data model

## Mirror

The only per-tenant state on the mirror side is the generic outbound
credential row (`internal/credential`), keyed by tenant + ecosystem name
— npm has one upstream per tenant at a time (see README.md), so there's
no per-upstream row to scope it to the way Docker/Helm need — and
`npm_upstream_url`, a raw key on `tenancy.Tenant.Settings`/
`org.Organization.Settings` (no dedicated table — the same "New settings
key" pattern every per-tenant knob in this codebase uses).

```mermaid
erDiagram
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure"

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "npm"
        text upstream_id "empty — one upstream at a time"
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

## Publish (`enterprise/npmpackage`)

```mermaid
erDiagram
    TENANTS ||--o{ NPM_PACKAGES : "publishes"
    NPM_PACKAGES ||--o{ NPM_PACKAGE_VERSIONS : "has"

    NPM_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        text name
        jsonb dist_tags "{'latest': '1.2.0', ...}"
        timestamptz created_at
        timestamptz updated_at
    }
    NPM_PACKAGE_VERSIONS {
        uuid id PK
        uuid package_id FK
        text version
        jsonb manifest "publish payload's version object, minus dist"
        text content_digest "sha256 — also the tarball's storage key"
        text shasum "sha1 hex — npm's legacy dist.shasum"
        text integrity "sha512 SRI — npm's dist.integrity"
        bigint size_bytes
        text deprecated "'' = not deprecated"
        timestamptz created_at
    }
```

`(tenant_id, name)` and `(package_id, version)` are both `UNIQUE` —
publishing over an existing version is rejected
(`npmpackage.ErrVersionExists`, a 409), matching real npm's own
immutable-per-version behavior. `dist_tags` is a plain jsonb map, updated
in place via `jsonb_set`/the jsonb `-` (remove-key) operator inside a
transaction (`SetDistTag`/`DeleteDistTag`,
`enterprise/npmpackage/postgres`) rather than a separate table — kurra
never needs to query "which packages have tag X", only "what does this
package's tag X point to".

A published version's tarball bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"npm-published", Name, Path:<tarball
filename>}.CacheKey()` — a distinct `Ecosystem` string from the mirror's
`"npm"` (never registered with `registry.Manager`, since published
content never goes through an upstream fetch at all) so a tenant's own
package can never collide with a mirrored one at the storage layer, even
if they happened to share a name. Written directly via
`cache.Gateway.PutDirect`/read via `GetDirect` — no upstream to defer to,
so none of `cache.Gateway.Fetch`'s populate-on-miss machinery applies
(same posture as `enterprise/helmregistry`'s virtual Helm registries).
