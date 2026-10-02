# npm: data model

## Mirror

The only per-tenant state on the mirror side is the generic outbound
credential row (`internal/credential`), keyed by tenant + ecosystem name:
npm has one upstream per tenant at a time (see README.md), so there's
no per-upstream row to scope it to the way Docker/Helm need; and
`npm_upstream_url`, a raw key on `tenancy.Tenant.Settings`/
`org.Organization.Settings` (no dedicated table: the same "New settings
key" pattern every per-tenant knob in this codebase uses). The mirror
registries themselves are rows of the shared `registries` table
(`internal/registries`).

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
filename>}.CacheKey()`: a plain content path, not a DB row (npm has no
`Version` field set on `Artifact` today; the tarball filename in `Path`
already encodes it).

## Hosted registries (`internal/npmpackage`)

```mermaid
erDiagram
    REGISTRIES ||--o{ NPM_PACKAGES : "holds"
    NPM_PACKAGES ||--o{ NPM_PACKAGE_VERSIONS : "has"

    NPM_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text name
        jsonb dist_tags "{'latest': '1.2.0', ...}"
        bigint rev "bumped by every write, same transaction"
        timestamptz created_at
        timestamptz updated_at
    }
    NPM_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version
        text version_key "canonical form of version"
        jsonb manifest "publish payload's version object, minus dist"
        text content_digest "sha256 of the tarball"
        text shasum "sha1 hex — npm's legacy dist.shasum"
        text integrity "sha512 SRI — npm's dist.integrity"
        bigint size_bytes
        text deprecated "'' = not deprecated"
        text published_by "user id of the publisher"
        text state "pending, ready or removed"
        timestamptz pending_since
        timestamptz removed_at
        text removed_by
        timestamptz created_at
    }
```

`(registry_id, name)`, `(package_id, version)` and `(package_id,
version_key)` are all `UNIQUE`: a name is unique within one registry (the
same name in another registry, even of the same tenant, is a different
package), and publishing over an existing version, or over another spelling
of it such as `v1.0.0` for `1.0.0`, is rejected
(`npmpackage.ErrVersionExists`, a 409), matching real npm's own
immutable-per-version behavior. `version_key` comes from
`tombstones.CanonicalVersion`. Versions are published as `ready` and reads
only see `ready` versions; `pending` and `removed` (with `removed_at`,
`removed_by`) are reserved for staged publishes and soft removal, and
unpublish still deletes the row. `dist_tags` is a plain jsonb map, updated
in place via `jsonb_set`/the jsonb `-` (remove-key) operator inside a
transaction under the package row's lock (`SetDistTag`/`DeleteDistTag`,
`internal/npmpackage/postgres`) rather than a separate table: kurra never
needs to query "which packages have tag X", only "what does this package's
tag X point to". `rev` starts at 1 and every later write to the package or
its versions (publish, deprecate, dist-tag, unpublish of one version)
increments it in the same transaction.

A published version's tarball bytes live in `storage.Store` under the
registry's prefix: `<registry-id>/npm/<name>/<file>`, the exact key the
registry purge deletes by prefix (`registries.StoragePrefix`). The gateway
artifact (`registry.Artifact{Ecosystem:"npm-published", Name, Path,
StorageKey}`) keeps a distinct `Ecosystem` string from the mirror's `"npm"`
for the catalog, usage and provenance records, and carries the explicit
`StorageKey`, which the gateway uses as is instead of its usual
tenant-prefixed key. Written via `cache.Gateway.PutFromBytes` inside the
publish transaction and read via `GetDirect`: no upstream to defer to, so
none of `cache.Gateway.Fetch`'s populate-on-miss machinery applies.
