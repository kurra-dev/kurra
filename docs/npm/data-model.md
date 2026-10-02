# npm: data model

## Mirror

A mirror is a row of the shared `registries` table (`internal/registries`):
its `upstream_url` is the npm registry it mirrors and its optional
`upstream_credential_id` references a tenant-scoped upstream credential
(`internal/upstreamcred`) that several mirrors may share.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : "has"
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "owns"
    UPSTREAM_CREDENTIALS |o--o{ REGISTRIES : "referenced by mirrors"

    REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "npm"
        text kind "mirror"
        text slug
        text upstream_url
        uuid upstream_credential_id FK "optional"
    }

    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text scheme "bearer / basic / raw"
        text username "basic only"
        bytea secret_encrypted "AES-256-GCM, decrypted only by Resolve"
    }
```

Cached tarball bytes live in `storage.Store` under the registry's own
prefix, `<registry-id>/npm/<name>/<tarball filename>`
(`registries.StoragePrefix`): a plain content path, not a DB row, deleted
with the registry. The packument cache is in-memory and keyed by tenant,
registry id and package (`registry.Artifact{Ecosystem:"npm", RegistryID,
Name, Version}.CacheKey()`), so two mirrors never share an entry.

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
increments it in the same transaction. A publish applies its dist-tags and
bumps `rev` in the transaction that inserts the version (a dist-tag naming a
version that doesn't exist fails the publish before the tarball is written);
the first publish of a package inserts the package row with `ON CONFLICT DO
NOTHING` and locks it, so concurrent first publishes wait for each other
instead of failing. Deprecate, unpublish of a version and unpublish of a
package take the `rev` the client read and fail with `ErrRevConflict`
(a 409) when it is no longer current; the packument's `_rev` is
`npmpackage.RevString`, `<rev>-<digest>`, and `ParseRev` reads the number
back.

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
