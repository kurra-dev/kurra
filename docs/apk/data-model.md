# apk: data model

## Hosted registries

```mermaid
erDiagram
    REGISTRIES ||--o{ APK_PACKAGES : "hosts"
    REGISTRIES ||--o{ APK_REPOS : "has"
    APK_REPOS ||--o{ APK_REPO_PACKAGES : "lists"
    APK_PACKAGES ||--o{ APK_REPO_PACKAGES : "listed as"
    APK_REPOS ||--o{ APK_SNAPSHOTS : "generates"

    APK_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text name
        text version "as in .PKGINFO, revision included"
        text version_key "canonical form"
        text arch "noarch or the architecture it is built for"
        text checksum "the C: value of the index entry, Q1 + base64 SHA-1 of the control segment"
        text sha256 "of the file, also the key of the stored file"
        bigint size_bytes
        text storage_key
        text signature_key "name of the key that signed the package, empty if unsigned"
        jsonb entry "the index entry fields the APKINDEX is rendered from"
        text published_by
        timestamptz removed_at "set by a removal, cleared by a restore"
        text removed_by
        timestamptz purged_at "set by a purge; the file is deleted"
    }
    APK_REPOS {
        uuid registry_id PK
        text branch PK
        text repo PK
        text arch PK
        uuid tenant_id FK
        bigint generation "counts changes to what the repository lists"
    }
    APK_REPO_PACKAGES {
        uuid registry_id PK
        text branch PK
        text repo PK
        text arch PK
        uuid package_id PK
        uuid tenant_id FK
    }
    APK_SNAPSHOTS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text branch
        text repo
        text arch
        bigint revision "grows per repository"
        bigint built_generation "the repository's counter the snapshot was built at"
        text state "pending, active or retired"
        text content_sha256 "the index content segment a signature covers"
        text content_key
        bigint content_size
        text signed_sha256 "the final signed APKINDEX.tar.gz, empty while unsigned"
        text signed_key
        bigint signed_size
        text signed_by "fingerprint of the registered key that verified"
        timestamptz activated_at
    }
```

Every table carries `tenant_id`, and every store call takes the tenant and the
registry id, so a registry id of another tenant finds nothing and the same
package in two hosted registries is two independent packages.

- **`apk_packages`** is one row per `.apk`. A registry holds at most one row
  per `(name, version_key, arch)`, so spelling variants of a version are one
  package and the same name and version built for two architectures is two
  rows. A removal sets `removed_at` and `removed_by` (and writes a removed
  tombstone); a purge sets `purged_at` and writes a purged tombstone. A removed
  or purged package is neither listed nor served, and the row stays so that the
  name and version are never reused. `(registry_id, sha256)` is indexed to find
  the rows that still reference a stored file.
- **`apk_repos`** exists once something is listed in the repository (branch,
  repository, architecture). Its row is the lock that orders changes and
  snapshots of one index, and its `generation` is how a snapshot knows whether
  it covers the latest change.
- **`apk_repo_packages`** says which packages a repository lists. A package may
  be listed in several repositories, and a repository lists every version
  published into it: apk picks the newest itself.
- **`apk_snapshots`** are the generated indexes. A repository serves its
  active snapshot. With tenant signing a snapshot is pending until a signature
  of its content verifies, a newer pending snapshot replaces an unsigned one,
  and the final signed `APKINDEX.tar.gz` (signature segment plus content
  segment) is stored when the signature is accepted. The newest three snapshots
  are kept. Unique indexes allow one active and one pending snapshot per
  repository.

Objects are stored under the registry's prefix in the tenant's bucket, so
purging the registry deletes them (a purge hook also deletes the rows):

| Key | Content |
|---|---|
| `{registry-id}/apk/pool/sha256/{sha256}` | a `.apk`, never rewritten with other bytes |
| `{registry-id}/apk/index/sha256/{sha256}` | a generated index content segment, or a signed `APKINDEX.tar.gz` |

A package name and version that was removed has a permanent tombstone
(`internal/tombstones`, the canonical form of the version), which a publish
checks. A restore clears a removed tombstone; a purged one is never cleared.

A per-registry advisory lock orders the deletion of `.apk` files against
uploads: an upload takes it shared while it lists its package and checks that
its file is stored, a purge and the cleanup of unreferenced files take it
exclusively while they decide which files nothing references and delete them.

The RSA signing keys of a registry are rows of the shared `registry_signing_keys`
table with `key_type` `rsa`: the label is the key name, the public key is stored as
PKIX PEM, and kurra holds no private key.

The permission `apk:publish` is a row of `permissions`, granted to the
`admin` and `publisher` roles. `apk:delete` is a row too, granted to `admin` only.

## Mirrors

A mirror *registry* (`registries` row of kind `mirror`, ecosystem `apk`) has no
table of its own: its upstream URL, credential reference and `settings`
(`branches`, `repositories`, `architectures`) are columns of `registries`; the
credential is a shared object that many mirrors may reference. Dispatch is by
URL path segment, not by the request's `Host` header, so a slug is unique per
tenant and ecosystem.

What a mirror caches is tracked in `cached_artifacts` (one row per stored
file, with its last access), which the eviction job reads; only rows whose
storage key lies under a mirror registry's prefix are ever evicted.

Cached bytes live in `storage.Store`, keyed by `registry.Artifact{Ecosystem:
"apk", RegistryID, Name, Version, Path: <branch>/<repository>/<architecture>/<file>}.CacheKey()`
under the registry's prefix. `RegistryID` is what lets two tenants', or one
tenant's several, apk mirrors share the `"apk"` ecosystem label without
colliding in storage or in the per-upstream rate limiter
(`internal/registry/apk.Adapter.UpstreamHost()` implements
`cache.upstreamHoster` for exactly this reason). `APKINDEX.tar.gz` is
live-proxied: the gateway keeps its last copy in memory only, to serve stale
and for the name lookup of the upload check.
