# Cargo: data model

A mirror registry has no Cargo-specific table: its state is the registry row
itself (`registries`: upstream URL and an optional reference to a shared
upstream credential, see the registries docs) and the files it caches in the
tenant's bucket. A hosted registry owns two tables, both carrying `tenant_id`
and `registry_id`; purging the registry deletes their rows (the
`cargopackage.NewPurgeHook` hook) and its storage prefix.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : "has"
    REGISTRIES ||--o{ CARGO_PACKAGES : "hosted registry owns"
    CARGO_PACKAGES ||--o{ CARGO_PACKAGE_VERSIONS : "has"

    CARGO_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text name "as the first publish spelled it; the index names the crate by it"
        text name_key "lowercase, _ read as -; unique per registry"
        bigint revision "bumped by every publish and every yank or unyank that changes a flag; the index ETag derives from it"
    }
    CARGO_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "as published; unique per crate"
        text version_key "canonical (build metadata dropped); unique per crate"
        jsonb metadata "publish payload: deps, features, links, rust_version, ..."
        text content_digest "sha256 of the .crate; the index cksum and the blob key"
        bigint size_bytes
        bool yanked "the flag cargo yank flips"
        text published_by
        text state "pending / ready / removed / purged"
        timestamptz pending_since
        timestamptz published_at "when the version became ready: the index pubtime"
        timestamptz removed_at
        text removed_by
    }
```

A version row is the claim on the version while its publish is pending; reads
see only `ready` rows. The index line is rebuilt from the row on every read, so
a yank is a row update.

The `.crate` bytes live in the tenant's bucket at
`<registry-id>/cargo/blobs/sha256/<content_digest>`, under the registry's
storage prefix. The key names the bytes, so a retry or a cleanup never acts on
a key that could hold other content, and two versions with identical bytes
share one object.

A permanent tombstone on the canonical crate name and version
(`internal/tombstones`) refuses publishing a removed version again.

Cached mirror `.crate` bytes live in `storage.Store` under the registry's
storage prefix (`<registry-id>/`), keyed by
`registry.Artifact{Ecosystem:"cargo", Name:<crate>, Version:<version>,
Path:<crate>-<version>.crate}.CacheKey()`, so removing the registry removes
its cache. Index files and `config.json` are held only in the gateway's
in-memory metadata cache, keyed by tenant and registry id, as the stale
fallback.
