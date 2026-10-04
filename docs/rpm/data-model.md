# rpm: data model

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ RPM_PACKAGES : "hosted only"
    REGISTRIES ||--o| RPM_REPO_STATE : "change counter"
    REGISTRIES ||--o{ RPM_SNAPSHOTS : "generated repomd.xml"
    REGISTRIES ||--o{ REGISTRY_SIGNING_KEYS : "tenant public keys"
    REGISTRIES }o--o| REGISTRY_CREDENTIALS : "mirror credential"

    RPM_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK "ON DELETE CASCADE"
        text name
        int epoch
        text version
        text release
        text arch
        text version_key "canonical version-release/arch, epoch left out"
        text summary
        text description
        text license
        text vendor
        text packager
        text url
        text source_rpm
        timestamptz build_time
        bigint size_installed
        bigint archive_size
        bigint header_start "main header byte range"
        bigint header_end
        jsonb provides "[{name, flags, epoch, version, release, pre}]"
        jsonb requires "same shape, also conflicts, obsoletes, recommends, suggests, supplements, enhances"
        jsonb files "[{path, kind}] kind is empty, dir or ghost"
        jsonb changelog "[{time, author, text}]"
        text content_digest "sha256 of the .rpm, and its blob key"
        bigint size_bytes
        text signed_by "key ids that verified"
        text published_by
        text state "pending, ready, removed, purged"
        timestamptz pending_since
        timestamptz removed_at
        text removed_by
        timestamptz created_at
    }
    RPM_REPO_STATE {
        uuid registry_id PK
        uuid tenant_id FK
        bigint generation "bumped when a package becomes ready"
    }
    RPM_SNAPSHOTS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK "ON DELETE CASCADE"
        bigint revision "UNIQUE per registry, grows"
        bigint built_generation "UNIQUE per registry"
        text state "pending, active, retired"
        bytea repomd "the repomd.xml bytes"
        text repomd_sha256
        bytea signature "the tenant's detached signature, once active under tenant signing"
        text signed_by
        timestamptz activated_at
    }
```

Every tenant-scoped row carries `tenant_id`, and every store method takes
the tenant and the registry id, so the same package in two hosted registries
is two independent packages and a registry id of another tenant finds
nothing. Purging a registry deletes its rows through a purge hook
(`rpmpackage.NewPurgeHook`).

## Packages

`rpm_packages` is a **flat table of NEVRA rows**, not a package-plus-versions
split: RPM's `primary.xml` lists every name, epoch, version, release and
architecture as its own `<package>`. `UNIQUE (registry_id, name, version,
release, arch)` and `UNIQUE (registry_id, name, version_key)` make a package
immutable and epoch-insensitive (the file name has no epoch, so two uploads
that differ only in epoch would share one path and one blob). The row is the
claim on the file name while an upload is in flight (`state = pending`): the
file is written with no transaction held, then the row turns `ready` and
the registry's change counter is bumped in the same short transaction. A
crash leaves a pending row, which is never listed or served; the reaper
(`KURRA_RPM_PENDING_GRACE`) deletes it once it is older than the grace period.
Readers see only `ready` rows. An administrator's removal turns a row
`removed` (`removed_at`, `removed_by`), writes the permanent removed
tombstone (`internal/tombstones`, keyed by the name and the canonical
`version-release/arch`, never the epoch) in the same transaction and bumps the
change counter; a restore turns it `ready` again and clears that tombstone; a
purge turns it `purged`, upgrades the tombstone to purged and deletes the
file. Removal, restore and purge find a row by name, canonical key and
epoch, under a row lock. A purge or reap deletes files under an exclusive
per-registry advisory lock that an upload's claim takes shared, and deletes a
file only when no other non-purged row of the registry references its digest.

The `.rpm` bytes are stored once, content-addressed, at
`<registry-id>/rpm/blobs/sha256/<sha256>`, registered in the artifact
catalog under the `rpm-published` ecosystem so a tenant's own packages never
share keys with a mirror's cached bytes. Usage is recorded under
`rpm-published`.

## Snapshots

A snapshot is one generated `repomd.xml`. Its metadata files are stored at
`<registry-id>/rpm/repodata/<sha256>-<type>.xml.gz`, named by the sha256 of
the compressed bytes, so the same package list always yields the same file
names and a loser of a regeneration race writes identical bytes. A snapshot
records the change counter (`rpm_repo_state.generation`) it was built at;
`UNIQUE (registry_id, built_generation)` keeps one snapshot per counter
value, so concurrent builders produce one and none leaves a published
package out of the newest snapshot. `revision` is assigned under a lock on
the counter row so revisions are in order.

Partial unique indexes allow at most one `active` and one `pending` snapshot
per registry. Without tenant signing a new snapshot becomes `active` and the
old one `retired`. With tenant signing it becomes `pending`, replacing (and
retiring) any earlier pending one, while the `active` snapshot keeps
serving; activating it stores the tenant's verified signature and retires the
previous active snapshot, all in one transaction that also checks the
snapshot is still the latest pending one.

## Mirrors

A mirror registry has no rows here. Cached bytes live in `storage.Store`
under the registry's own prefix, keyed by `registry.Artifact{Ecosystem:"rpm",
RegistryID, Name:<name, if parsed>, Version:<version-release, if parsed>,
Path:<full repo-relative path>}.CacheKey()`, so two registries'
identical-looking paths never collide in storage or in the per-upstream rate
limiter (`Adapter.UpstreamHost()` implements `cache.upstreamHoster`).
Checksum-named `repodata/` files have no natural `Name`, same as apt's
`by-hash`.
