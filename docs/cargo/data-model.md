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

A version row is the claim on the version while its publish is pending; a
download serves only `ready` rows, and the index lists `ready`, `removed` and
`purged` rows (the last two as `yanked`, whatever the author's own flag says).
The index line is rebuilt from the row on every read, so a yank is a row
update. `yanked` is the author's flag and is independent of `state`: restoring
a removed version brings it back as it was.

A removal sets `state = 'removed'` with `removed_at` and `removed_by` and
writes a permanent `removed` tombstone on the canonical crate name and
version in the same transaction as the revision bump. A restore reverses all
three and clears the tombstone. A purge sets `state = 'purged'` and upgrades
the tombstone to `purged`, which is never cleared; the row is kept, so the
version number stays taken. Every write locks the crate row. A pending row
must carry `pending_since` (a check constraint, indexed for the reaper). A
publish's claim takes a shared advisory lock on the registry's content, and a
purge or reap takes it exclusively while it decides which objects no live row
references and deletes them.

The `.crate` bytes live in the tenant's bucket at
`<registry-id>/cargo/blobs/sha256/<content_digest>`, under the registry's
storage prefix. The key names the bytes, so a retry or a cleanup never acts on
a key that could hold other content, and two versions with identical bytes
share one object.

A permanent tombstone on the canonical crate name and version
(`internal/tombstones`) refuses publishing a removed version again.

### Namespace and trust tables

Not Cargo-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that published it) and `shadow_public_overrides` (primary key
tenant, ecosystem, name; `override_by`, `override_at`). The Cargo name in all
three is the crate's name key (lowercase, `_` read as `-`).
`cargopackage.Store` answers the two Cargo questions those need:
`AllVersionsPurged(tenant, name)` (true when no version of the crate in any of
the tenant's registries is in a state other than `purged`, or there is no row)
and `FindHostedName` (a crate whose name key matches reservation globs in
another hosted registry (of the tenant, or of the organisation for an
organization-wide reservation) that still has a non-purged
version). Both are registered per ecosystem in `cmd/kurra`
(`reservations.PurgeCheckers`, `reservations.HostedNameFinders`). The Cargo
prober (`internal/cargohosted.Prober`) and `catalog.PrefixChecker` (is
anything cached under a mirror's key prefix, here
`<registry-id>/cargo/<name>/`) back the guardrail's cache fallback.

Cached mirror `.crate` bytes live in `storage.Store` under the registry's
storage prefix (`<registry-id>/`), keyed by
`registry.Artifact{Ecosystem:"cargo", Name:<crate>, Version:<version>,
Path:<crate>-<version>.crate}.CacheKey()`, so removing the registry removes
its cache. Index files and `config.json` are held only in the gateway's
in-memory metadata cache, keyed by tenant and registry id, as the stale
fallback.
