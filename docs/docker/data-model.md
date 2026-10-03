# Docker / OCI: data model

A Docker registry is a row of `registries` (`ecosystem = 'docker'`), hostname
addressed, with a kind of `mirror` or `hosted`. A mirror's `upstream_url` and
optional `upstream_credential_id` (a `registry_credentials` row, shared with
every mirror that references it) say where it fetches from. The slug and the
hostname never change and are never reused.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ OCI_REPOS : "hosted: one per repository"
    REGISTRIES ||--o{ OCI_BLOBS : "hosted: one per digest"
    REGISTRIES ||--o{ OCI_MANIFESTS : "hosted: one per digest"
    OCI_REPOS ||--o{ OCI_REPO_BLOBS : "links a blob (push or mount)"
    OCI_REPOS ||--o{ OCI_REPO_MANIFESTS : "links a manifest"
    OCI_REPOS ||--o{ OCI_TAGS : "tag -> manifest digest"
    OCI_REPOS ||--o{ OCI_UPLOADS : "resumable sessions"
    OCI_MANIFESTS ||--o{ OCI_MANIFEST_REFS : "config, layers, children"

    OCI_BLOBS {
        uuid registry_id PK
        text digest PK
        bigint size
        text storage_key "<registry id>/oci/blobs/..."
    }
    OCI_MANIFESTS {
        uuid registry_id PK
        text digest PK
        text media_type
        text storage_key "<registry id>/oci/manifests/<sha256>"
        text artifact_type
        text subject_digest "set for referrers"
    }
```

Every table carries `tenant_id` and `registry_id`. A blob is stored once per
registry and each repository holds a link to it, so the same digest in two
repositories is one object, and a repository cannot read a blob it has no link
to. Manifests are stored exactly as pushed; tags list in byte order.

## Mirrors: catalog rows and cache entries

A mirror's cache entries and its catalog and image-metadata rows are keyed by
the mirror registry's id. The `upstream_id` columns of `cached_artifacts`,
`oci_image_tags`, `oci_manifest_entries`, `oci_image_config_history` and
`oci_helm_chart_metadata` hold that id for a Docker mirror (and the id of an
upstream row for a Helm mirror), so they carry no foreign key to
`oci_upstreams`. Cache entries are stored under
`registry.Artifact{Ecosystem:"docker", UpstreamID:<registry id>,
RegistryID:<registry id>, Name:<repository>,
Path:"manifests/"+digest or "blobs/"+digest}.CacheKey()`, which names the id
once, so two mirrors of one upstream never share an entry.

## Docker Hub quota: not a Postgres table

`cache.UpstreamQuota`'s snapshot (`Limit`, `Remaining`, `ResetAt`,
`ObservedAt`) lives in **Valkey** (`quota.ValkeyStore`) or an in-memory map
(`quota.MemStore`, single-replica/test posture), never in Postgres: it is a
short-lived, best-effort cache of Docker Hub's own signal. A mirror registry
with an upstream credential is keyed by
`"dockerhub-quota:credential:" + credentialID`; one without by
`"dockerhub-quota:anonymous:" + upstreamHost`, shared across tenants, because
the anonymous limit is per egress address. Anything else (Helm upstream rows)
keeps `"dockerhub-quota:" + tenantID + ":" + upstreamHost`. A lookup failure
fails open. The upstream rate-limit bucket follows the same split: per
`upstreamHost#credentialID` for a credentialed mirror, per upstream host
otherwise.

## What goes with a registry

Removing a registry hides it; purging it deletes everything under
`<registry id>/` in the tenant's bucket and, through the registry purge hook,
every `oci_*` row of the registry. The rows of the older `oci_upstreams` table
and its hostname claims remain for Helm.
