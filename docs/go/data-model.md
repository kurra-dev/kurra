# Go modules: data model

A mirror keeps no Go-specific rows: its upstream URL and optional shared
upstream credential reference are columns of its registry row, and its cached
bytes live in `storage.Store` under the registry's own prefix
(`registries.StoragePrefix`), keyed by `registry.Artifact{Ecosystem:"go",
RegistryID:<registry id>, Name:<module path>, Version:<version>,
Path:"info"|"mod"|"zip"}.CacheKey()`: three separate storage entries per
version, per registry. `@latest`, `@v/list` and checksum database responses are
not stored; the last good copy of each is kept in memory for stale serving.

A hosted registry owns two tables, both carrying `tenant_id` and `registry_id`
so every query is scoped to one registry of one tenant and purging the registry
deletes them with it:

```mermaid
erDiagram
    REGISTRIES ||--o{ GO_MODULES : "hosted registry holds"
    GO_MODULES ||--o{ GO_MODULE_VERSIONS : "has"

    GO_MODULES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text escaped_module "GOPROXY-escaped path; unique per registry"
    }
    GO_MODULE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid module_id FK
        text version "canonical, e.g. v1.2.3 or v2.0.0+incompatible"
        text version_key "tombstones.CanonicalVersion"
        text go_mod_content "the .mod served"
        text content_digest "sha256 of the zip"
        bigint size_bytes
        text published_by
        text state "pending | ready | removed | purged"
        timestamptz pending_since
        timestamptz published_at "when the version became ready; the ETag and Last-Modified"
        timestamptz commit_time "optional; the Time of the .info"
        timestamptz removed_at
        text removed_by
    }
```

- **Key.** A module is keyed by its path in the GOPROXY wire-escaped form
  (`module.EscapePath`), so paths that differ in letter case are distinct
  modules. A version is unique per module by its text and by its canonical key.
  The key is internal: the catalog rows (`cached_artifacts.name` and `version`,
  for a mirror and for an uploaded module), the blocked-artifact index and the
  governance, advisory-verdict and release-time rows name a module by its own
  spelling (`github.com/Azure/x`, `v1.0.0-RC1`). A mirror's object keys stay in
  the escaped spelling.
- **State.** A version is `pending` while its upload is in flight (the row is the
  claim on the version), `ready` once published, and `removed` or `purged`
  after a removal. Readers see only `ready` versions. Rows are never deleted by
  a removal; a removed or purged version, and any tombstone on the module path
  and version, makes an upload of it a `409`.
- **Removal.** A removal sets `state = removed`, `removed_at` and `removed_by`
  and writes a `removed` tombstone (`internal/tombstones`) on the case-folded
  module path and the canonical version in the same transaction; the zip stays.
  A restore within the registry's `retention_days` returns the row to `ready`
  and clears that tombstone. A purge sets `state = purged`, upgrades the
  tombstone to `purged` (permanent) and deletes the zip when no row of the
  registry that is not `purged` has the same `content_digest`. Tombstones live
  outside these tables, so purging a registry keeps them.
- **Pending rows.** A `pending` row always has `pending_since`. The reaper
  deletes the ones older than its grace period, and the module row when it was
  the module's only version row.
- **Storage.** The zip is written once, content-addressed, to
  `<registry-id>/go/blobs/sha256/<digest>`, under the registry's storage prefix
  (`registries.StoragePrefix`). Nothing is ever written to a key that could hold
  other bytes, and a failed write never deletes one.
- **Purging a registry** deletes both tables' rows for it through a purge hook
  (`gomodpackage.NewPurgeHook`) and its storage prefix.

### Namespace and trust tables

Not Go-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that uploaded it) and `shadow_public_overrides` (primary key
tenant, ecosystem, name; `override_by`, `override_at`). The Go name in all three
is the case-folded module path, unescaped. `gomodpackage.Store` answers the two
Go questions those need: `AllVersionsPurged(tenant, path)` (true when no version
of the module in any of the tenant's registries is in a state other than
`purged`, or there is no row) and `FindHostedName` (a module whose case-folded
path matches reservation globs in another hosted registry (of the tenant, or of
the organisation for an organization-wide reservation)
that still has a non-purged version; `escaped_module` with its `!` characters
dropped is the case-folded path). Both are registered per ecosystem in
`cmd/kurra` (`reservations.PurgeCheckers`, `reservations.HostedNameFinders`). The
Go prober (`internal/gomodhosted.Prober`) and `catalog.PrefixChecker` (is
anything cached under a mirror's key prefix, here
`<registry-id>/go/<registry-id>/<escaped module>/v<digit>`) back the
guardrail's cache fallback.
