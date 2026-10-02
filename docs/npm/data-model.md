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
        text state "pending, ready, removed or purged"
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
`tombstones.CanonicalVersion`. A version row is `pending` while its publish
is in flight (the row is the claim), `ready` once published, `removed` after
a soft removal (`removed_at`, `removed_by`; the tarball is kept) and `purged`
once its tarball is deleted. Reads only see `ready` versions, and a row is
never deleted by an unpublish: the unique keys keep holding the version's
place, so a removed or purged version cannot be published again.
`dist_tags` is a plain jsonb map, updated
in place via `jsonb_set`/the jsonb `-` (remove-key) operator inside a
transaction under the package row's lock (`SetDistTag`/`DeleteDistTag`,
`internal/npmpackage/postgres`) rather than a separate table: kurra never
needs to query "which packages have tag X", only "what does this package's
tag X point to". `rev` starts at 1 and every later write to the package or
its versions (publish, deprecate, dist-tag, removal, restore) increments it
in the same transaction. A publish is three steps (see "Publishing and
pending claims" below); the first publish of a package inserts the package row
with `ON CONFLICT DO NOTHING` and locks it, so concurrent first publishes
wait for each other instead of failing, and that publish leaves `rev` at 1.
Deprecate, unpublish of a version and unpublish of a package take the `rev`
the client read and fail with `ErrRevConflict` (a 409) when it is no longer
current (an administrator's removal carries none); the packument's `_rev` is
`npmpackage.RevString`, `<rev>-<digest>`, and `ParseRev` reads the number
back.

### Publishing and pending claims

`PublishVersion` does not hold a transaction across the tarball write:

1. A short transaction find-or-creates the package row, locks it, refuses a
   tombstoned name and version (`ErrVersionRemoved`, a 409), and inserts the
   version as `pending` with `pending_since`. The unique keys are the claim:
   a concurrent publish of the same version (or another spelling) gets
   `ErrVersionExists` at once, before it touches storage, so nothing here
   ever overwrites a tarball another publish owns. Dist-tags are checked
   here, before the write, so a bad tag leaves no tarball.
2. The tarball is written with `cache.Gateway.PutFromBytes`. If that fails the
   claim is deleted (and the package row too when it holds no versions at
   all, so a failed first publish does not leave the name owned).
3. A second short transaction locks the package, turns the row `ready`
   (`WHERE state = 'pending'`, so a claim the reaper already removed is
   `ErrClaimLost`, a 409 that published nothing), merges the dist-tags and
   bumps `rev`.

A crash between the steps, or a failure of the last one, leaves a pending row
and possibly a tarball. The reaper (`internal/npmpackage/reaper`, a periodic
River job like the registry retention job, `KURRA_NPM_REAPER_INTERVAL`,
default 5 minutes) removes pending rows older than `KURRA_NPM_PENDING_GRACE`
(default 15 minutes, far longer than a publish is allowed to take) together
with the tarball at the claim's own key. It locks the package and the row
(`FOR UPDATE`, package first like every other write), deletes the tarball and
then the row, so a publish that finishes concurrently waits and finds its
claim gone. The key is derived from the version the claim holds, and the
claim holds that version's unique key, so no other row can own that tarball:
the reaper never deletes a tarball of a `ready`, `removed` or `purged`
version. It checks no entitlement and records `hosted.pending_reaped`. A
pending claim blocks the same version with a 409 until it is reaped.

### Removal, restore and purge

`npmpackage.Store.RemoveVersion`/`RemovePackage` set `state = 'removed'` with
`removed_at` and `removed_by`, write a `removed` tombstone
(`internal/tombstones`, canonical name and version key) in the same
transaction, drop the dist-tags that pointed at the version and recompute
`latest` (highest stable version, else highest prerelease) when it was the
latest, and bump `rev`. Nothing is deleted: the tarball stays, the package
row stays (so the hosted registry keeps the name and new versions are
accepted at once). `RestoreVersion` turns a removed version `ready` again
inside the registry's retention (`registries.RestoreCutoff`), clears its
removed tombstone and moves `latest` back only if the restored version is
the highest stable one. `PurgeVersion`/`PurgePackage` mark a removed version
`purged` and upgrade its tombstone to `purged` in one transaction; the
handler deletes the tarball afterwards, and repeating the purge repeats the
delete. A purged tombstone is never cleared. A purged registry's rows are
deleted by the purger's npm hook (`npmpackage.NewPurgeHook`,
`registries.PurgeHook`); the tombstones stay.

### Namespace and trust tables

Not npm-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that published it) and `shadow_public_overrides` (primary key
tenant, ecosystem, name; `override_by`, `override_at`). `npmpackage.Store`
answers the two npm questions those need: `AllVersionsPurged(tenant, name)`
(true when no version of the name in any of the tenant's registries is left
in a state other than `purged`, or there is no row) and `FindHostedName`
(a package matching reservation globs in another hosted registry of the
organisation that still has a non-purged version). Both are registered per
ecosystem in `cmd/kurra` (`reservations.PurgeCheckers`,
`reservations.HostedNameFinders`); an ecosystem that registers none reports
"not purged" and finds nothing. The npm prober
(`internal/npmhosted.Prober`) and `catalog.PrefixChecker` (is anything cached
under a mirror's key prefix) back the guardrail's cache fallback.

A published version's tarball bytes live in `storage.Store` under the
registry's prefix: `<registry-id>/npm/<name>/<file>`, the exact key the
registry purge deletes by prefix (`registries.StoragePrefix`). The gateway
artifact (`registry.Artifact{Ecosystem:"npm-published", Name, Path,
StorageKey}`) keeps a distinct `Ecosystem` string from the mirror's `"npm"`
for the catalog, usage and provenance records, and carries the explicit
`StorageKey`, which the gateway uses as is instead of its usual
tenant-prefixed key. Written via `cache.Gateway.PutFromBytes` between the
publish's two transactions and read via `GetDirect` only after a lookup of the
`ready` version row the file name maps to (`npmpackage.VersionFromTarball`):
no upstream to defer to, so none of `cache.Gateway.Fetch`'s populate-on-miss
machinery applies, and a blob with no ready row is a 404.
