# apt: data model

## Hosted registries

```mermaid
erDiagram
    REGISTRIES ||--o{ APT_PACKAGES : "hosts"
    REGISTRIES ||--o{ APT_SUITES : "has"
    APT_SUITES ||--o{ APT_SUITE_PACKAGES : "lists"
    APT_PACKAGES ||--o{ APT_SUITE_PACKAGES : "listed as"
    APT_SUITES ||--o{ APT_SNAPSHOTS : "generates"

    APT_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text name
        text version "as in the control file, epoch included"
        text file_version "without the epoch, as the pool file name carries it"
        text arch
        text version_key "canonical epoch:version-revision/arch"
        text control "the control paragraph, without Filename, Size and checksums"
        text sha256 "also the key of the stored file"
        text sha512
        text md5
        bigint size_bytes
        timestamptz removed_at "set by a removal, cleared by a restore"
        text removed_by
        timestamptz purged_at "set by a purge; the file is deleted"
    }
    APT_SUITES {
        uuid registry_id PK
        text suite PK
        uuid tenant_id FK
        bigint generation "counts changes to what the suite lists"
    }
    APT_SUITE_PACKAGES {
        uuid registry_id PK
        text suite PK
        uuid package_id PK
        text component
        timestamptz superseded_at "set when a newer version replaced this listing"
    }
    APT_SNAPSHOTS {
        uuid id PK
        uuid registry_id FK
        text suite
        bigint revision "grows per suite"
        bigint built_generation "the suite's counter the snapshot was built at"
        text state "pending, active or retired"
        bytea release "the generated Release file"
        timestamptz release_date
        timestamptz valid_until
        jsonb files "path, sha256, sha512, size of each index file"
        bytea release_gpg "the tenant's armored detached signature, as uploaded"
        bytea in_release "the tenant's cleartext signed copy, as uploaded"
        text signed_by
    }
```

Every table carries `tenant_id`, and every store call takes the tenant and the
registry id, so a registry id of another tenant finds nothing and the same
package in two hosted registries is two independent packages.

- **`apt_packages`** is one row per `.deb`. Two uniqueness rules per registry:
  `(name, file_version, arch)`, because the pool file name carries no epoch, and
  `(name, version_key)`, so `1.0` and `0:1.00` are one package.
  A removal sets `removed_at` and `removed_by` (and writes a removed
  tombstone); a purge sets `purged_at` and writes a purged tombstone. A removed
  or purged package is neither listed nor served, and the row stays so that the
  name and version are never reused. `(registry_id, sha256)` is indexed to find
  the rows that still reference a stored file.
- **`apt_suites`** exists once something is listed in the suite. Its row is the
  lock that orders changes and snapshots of one suite, and its `generation` is
  how a snapshot knows whether it covers the latest change.
- **`apt_suite_packages`** says which package a suite lists, under which
  component. A package is listed in a suite once. A newer version of the same
  package and architecture sets `superseded_at` on the older listing (under the
  suite's lock, with dpkg's version ordering); the row stays, the index stops
  listing it, and the package row and its file stay. Supersede writes no
  tombstone.
- **`apt_snapshots`** are the generated `Release` files. A suite serves its
  active snapshot. With tenant signing a snapshot is pending until its
  signatures verify, a newer pending snapshot replaces an unsigned one, and the
  signatures are stored as uploaded so they can be served byte for byte. The
  index files a snapshot lists are stored by checksum; retired snapshots stay,
  and the last three that were served keep answering by-hash requests. Unique
  indexes allow one active and one pending snapshot per suite.

Objects are stored under the registry's prefix in the tenant's bucket, so
purging the registry deletes them (a purge hook also deletes the rows):

| Key | Content |
|---|---|
| `{registry-id}/apt/pool/sha256/{sha256}` | a `.deb`, never rewritten with other bytes |
| `{registry-id}/apt/index/sha256/{sha256}` | a generated `Packages`, `Packages.gz` or `Packages.xz` |

A package name, version and architecture that was removed has a permanent
tombstone (`internal/tombstones`, canonical form `epoch:version-revision/arch`),
which a publish checks. A restore clears a removed tombstone; a purged one is
never cleared.

A per-registry advisory lock orders the deletion of `.deb` files against
uploads: an upload takes it shared while it lists its package and checks that
its file is stored, a purge and the cleanup of unreferenced files take it
exclusively while they decide which files nothing references and delete them.

## Mirrors

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    TENANTS ||--o{ REGISTRY_CREDENTIALS : "may configure"
    REGISTRY_CREDENTIALS ||--o{ REGISTRIES : "referenced by mirrors"

    REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "apt"
        text kind "mirror"
        text slug UK "unique per tenant and ecosystem — matched against the request path"
        text upstream_url "the real repo's base URL, e.g. https://deb.debian.org/debian"
        uuid upstream_credential_id FK "optional"
    }
    REGISTRY_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text scheme "bearer / basic / raw"
        bytea secret_ciphertext "AES-256-GCM"
    }
```

A mirror *registry* (`registries` row of kind `mirror`) has no table of its
own: its upstream URL and credential reference are columns of `registries`;
the credential is a shared object (`registry_credentials`) that many mirrors
may reference. Dispatch is by URL path segment, not by the request's `Host`
header, so a slug is unique per tenant and ecosystem.
What a mirror caches is tracked in `cached_artifacts` (one row per stored file,
with its last access), which the eviction job reads through the index on
`(ecosystem, last_accessed_at)`; only rows whose storage key lies under a
mirror registry's prefix are ever evicted.

Cached bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"apt", UpstreamID or RegistryID, Name:<pkg, if
parsed>, Version:<version, if parsed>, Path:<full dists/... or pool/...
path>}.CacheKey()`; a mirror registry's keys sit under the registry's prefix.

`RegistryID` is what lets two tenants', or one tenant's
several, apt mirrors share the `"apt"` ecosystem label without colliding in
storage or in the per-upstream rate limiter
(`internal/registry/apt.Adapter.UpstreamHost()` implements
`cache.upstreamHoster` for exactly this reason).

`by-hash` artifacts (an index file, not a package) have no natural `Name`:
`CacheKey()` omits an empty `Name` segment the same way it omits an empty
`Version`, since a literal `"//"` in the resulting storage key is rejected by a
real S3-compatible backend's `HeadObject`.
