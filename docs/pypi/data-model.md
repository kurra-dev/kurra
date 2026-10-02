# PyPI: data model

A mirror registry has no PyPI-specific table: its state is the registry row
itself (`registries`: upstream URL and an optional reference to a shared
upstream credential, see the registries docs) and the files it caches in the
tenant's bucket. A hosted registry
owns three tables, all carrying `tenant_id` and `registry_id`.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : "has"
    REGISTRIES ||--o{ PYPI_PACKAGES : "hosted registry owns"
    PYPI_PACKAGES ||--o{ PYPI_RELEASES : "has"
    PYPI_RELEASES ||--o{ PYPI_PACKAGE_FILES : "has"

    PYPI_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text normalized_name "PEP 503 form; unique per registry"
        text display_name "as the first upload spelled it"
        bigint revision "bumped by every write; keys the index ETag"
    }
    PYPI_RELEASES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "first-seen spelling"
        text canonical_version "PEP 440 canonical; unique per package"
        text state "active / removed / purged"
        bool yanked "PEP 592 flag; shown on every file of the release"
        text yanked_reason
        timestamptz yanked_at
        text yanked_by
        timestamptz removed_at
        text removed_by
    }
    PYPI_PACKAGE_FILES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        uuid release_id FK
        text filename "unique per package"
        text filetype "sdist / bdist_wheel"
        text pyversion
        jsonb metadata "upload form fields"
        text sha256 "stored bytes; also the blob key"
        text md5
        text blake2b_256
        bigint size_bytes
        text requires_python
        timestamptz upload_time
        bool has_metadata "wheel METADATA stored"
        text metadata_sha256 "its blob key"
        text provenance_sha256 "PEP 740 attestations blob key, empty for none"
        text uploaded_by
        text state "pending / ready / removed / purged"
        timestamptz pending_since
    }
```

Names are unique per registry, releases per project and canonical version, and
files per project and filename. A release has at most one live (`pending` or
`ready`) sdist, enforced by a partial unique index. Every read sees `ready`
files only. The `pending` row is the claim on a filename while an upload
writes its content; see the upload order in the README. A removal sets the
release and its ready files `removed` (sharing one `removed_at`, which is how a
restore finds the files the release's removal took) and writes a permanent
tombstone (`internal/tombstones`) on the canonical version; the project row
stays, so the registry keeps the name. A file removed on its own is `removed`
with its own `removed_at`. Purge turns removed rows `purged` and upgrades the
tombstone to `purged`; the rows are never deleted by it, so a removed or
purged filename stays recorded and is never reused. Every write locks the
project row, then the release row. A pending row must carry `pending_since`
(a check constraint, indexed for the reaper). An upload's claim takes a
shared advisory lock on the registry's content, and a purge or reap takes it
exclusively while it decides which objects no live row references and deletes
them.

File contents live in `storage.Store` at content-addressed keys under the
registry's storage prefix: `<registry-id>/pypi/blobs/sha256/<sha256>` for a
file, `.../<metadata_sha256>` for a wheel's METADATA and
`.../<provenance_sha256>` for the attestations array an upload carried. Yank is
stored on the release, not the file: a file added to a yanked release is
yanked with it, and unyank is one row update. The catalog row of a
file records `registry.Artifact{Ecosystem:"pypi-published", Name:<project>,
Version:<version>, Path:<filename>, StorageKey:<that key>}`.

### Namespace and trust tables

Not PyPI-specific, shared with the other ecosystems (`internal/reservations`):
`registry_reserved_names` (per-registry reservations, unique across the
organisation), `ever_hosted_names` (primary key tenant, ecosystem, name; the
first registry that uploaded it) and `shadow_public_overrides` (primary key
tenant, ecosystem, name; `override_by`, `override_at`). The PyPI name in all
three is the PEP 503 normalized name. `pypipackage.Store` answers the two
PyPI questions those need: `AllVersionsPurged(tenant, name)` (true when no
file of the project in any of the tenant's registries is left in a state other
than `purged`, or there is no row) and `FindHostedName` (a project whose
normalized name matches reservation globs in another hosted registry of the
organisation that still has a non-purged file). Both are registered per
ecosystem in `cmd/kurra` (`reservations.PurgeCheckers`,
`reservations.HostedNameFinders`). The PyPI prober
(`internal/pypihosted.Prober`) and `catalog.PrefixChecker` (is anything cached
under a mirror's key prefix, here `<registry-id>/pypi/<name>/`) back the
guardrail's cache fallback.

Mirror files are cached under
`registry.Artifact{Ecosystem:"pypi", Name:<package>, Path:<hash>/<file>}.CacheKey()`
in the tenant's bucket, under the mirror's own storage prefix.
