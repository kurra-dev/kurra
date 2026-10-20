# Maven: data model

A mirror's only per-tenant state is its registry row (`upstream_url` and
optionally `upstream_credential_id`, which names a shared upstream credential of
the tenant), as for [npm](../npm/data-model.md). A hosted registry owns packages, versions, snapshot
builds and files, all scoped by tenant and registry, and a list of plugin
prefixes per group.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ MAVEN_PACKAGES : "hosted registry has"
    MAVEN_PACKAGES ||--o{ MAVEN_PACKAGE_VERSIONS : has
    MAVEN_PACKAGE_VERSIONS ||--o{ MAVEN_SNAPSHOT_BUILDS : "snapshot has"
    MAVEN_PACKAGE_VERSIONS ||--o{ MAVEN_PACKAGE_FILES : has
    MAVEN_SNAPSHOT_BUILDS ||--o{ MAVEN_PACKAGE_FILES : "timestamped files"
    REGISTRIES ||--o{ MAVEN_GROUP_PLUGINS : "plugin prefixes"

    MAVEN_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text group_id "literal; UNIQUE with registry_id and artifact_id"
        text artifact_id "literal"
        timestamptz updated_at "moves forward at least a second per change; lastUpdated derives from it"
    }

    MAVEN_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "the version directory as written"
        text version_key "canonical key (the literal version: 1.0 and 1.0.0 are different); UNIQUE with package_id"
        bool is_snapshot
        text state "staged, ready, removed, purged"
        text lease_principal "who holds a staged version"
        timestamptz lease_expires_at
        timestamptz commit_requested_at "the client's metadata PUT"
        timestamptz published_at "when the version became ready"
        timestamptz removed_at
    }

    MAVEN_SNAPSHOT_BUILDS {
        uuid id PK
        uuid version_id FK
        text build_timestamp "yyyyMMdd.HHmmss"
        int build_number "UNIQUE with version_id and timestamp"
        text state "staged, ready"
        text lease_principal
        timestamptz lease_expires_at
        timestamptz published_at
    }

    MAVEN_PACKAGE_FILES {
        uuid id PK
        uuid version_id FK
        uuid build_id FK "snapshot build files only"
        text path "repository-relative layout path; UNIQUE with version_id"
        text kind "content, signature, sigstore"
        text state "pending, complete"
        text content_digest "sha256 hex = blob key"
        text sha1
        text md5
        text sha512
        bigint size_bytes
        text sig_state "unverified, valid, invalid (signature files)"
        text claimed_by "the principal that holds a pending claim"
        text claim_token "names the request that holds it"
    }

    MAVEN_GROUP_PLUGINS {
        uuid id PK
        uuid registry_id FK
        text group_id
        text prefix "UNIQUE with registry_id and group_id"
        text artifact_id
        text name
    }

    REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "maven"
        text kind "mirror or hosted"
        text slug "unique per tenant and ecosystem, immutable"
        jsonb settings "hosted: version_policy, signature_policy"
    }
```

A new version is `staged`: its files are stored but none is served and no
metadata lists it, until the client's artifact-level `maven-metadata.xml`
commits it (`commit_requested_at`) and no file is `pending`, when it turns
`ready`. A snapshot version becomes ready with its first ready build; a build is
committed by the version-level metadata that names it. Reads (files, checksums,
metadata) see only `complete` files of `ready` versions and, for a snapshot build
file, of `ready` builds.

A file row is the claim on its path while the bytes are written
(`state = pending`, `claim_token` names the request), so a concurrent deploy of
the same path is refused before it touches storage and a completion whose claim
was taken over fails. The row stays, with its digests, once complete; checksum
sidecars are not rows. Package and version rows are created with
`INSERT ... ON CONFLICT DO NOTHING` under a lock on the package row, so parallel
PUTs of a new artifact all succeed.

`removed` is set by the admin removal of a release (`removed_at`, `removed_by`),
with a permanent record in `registry_tombstones` (keyed on the canonical
`groupId:artifactId` and version) written in the same transaction; a snapshot, or
a version that was never ready, is deleted. A restore inside the registry's
retention period returns the row to `ready` and deletes the removal tombstone.
`purged` is set by a purge: the tombstone becomes a purged one that is never
cleared, the version's pending file claims are deleted and the objects no file of
a live (not purged) version of the registry references are deleted; the version
and file rows stay, so a repeated purge can retry the delete and the version key
stays taken. The reaper deletes `pending` file rows whose `claimed_at` is older
than the grace period, with the staged build, version and package rows they alone
kept. Purging a registry deletes every row through the purge hook; the tombstones
stay.

Cached mirror bytes live in `storage.Store` under the registry's own prefix
(`<registry-id>/` followed by
`registry.Artifact{Ecosystem:"maven", Name:<groupId:artifactId>,
Version:<version>, Path:<full Maven-2-layout path>}.CacheKey()`), so removing a
registry removes its cache and two mirrors never share an object. The guardrail's
cache fallback asks `catalog.PrefixChecker` whether anything is cached under
`<registry-id>/maven/<groupId:artifactId>/`. Live-proxied
metadata copies are kept in memory per tenant and registry. A hosted
registry's files live under its own prefix at
`<registry-id>/maven/blobs/sha256/<sha256>`.

Three more tables are not Maven-specific and are shared with the other
ecosystems (`internal/reservations`): `registry_reserved_names` (per-registry
reservations, unique across the organisation, or within the tenant for a
tenant-only one), `ever_hosted_names` (primary key
tenant, ecosystem, name; the first registry that deployed it) and
`shadow_public_overrides` (primary key tenant, ecosystem, name; `override_by`,
`override_at`). The Maven name in the last two is the lowercase
`groupId:artifactId`, and a reservation is a lowercase groupId prefix.
`mavenpackage.Store` answers the two Maven questions those need:
`AllVersionsPurged(tenant, name)` and `FindHostedName` (an artifact whose
lowercase `group_id` matches reservation globs in another hosted registry (of the
tenant, or of the organisation for an organization-wide reservation) that still
has a non-purged version). Both are registered per
ecosystem in `cmd/kurra` (`reservations.PurgeCheckers`,
`reservations.HostedNameFinders`), next to `mavenhosted.Prober`.
