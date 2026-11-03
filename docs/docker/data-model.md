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
        text storage_key "<registry id>/oci/manifests/<sha256>-<id>"
        text artifact_type
        text subject_digest "set for referrers"
    }
```

Every table carries `tenant_id` and `registry_id`. A blob is stored once per
registry and each repository holds a link to it, so the same digest in two
repositories is one object, and a repository cannot read a blob it has no link
to. Manifests are stored exactly as pushed; tags list in byte order.

## Removal and collection

A removal is a state of the repository's link to a manifest, so the other
repositories that hold the digest are unaffected:

- `oci_repo_manifests.removed_at` and `removed_by` say when and by whom a
  manifest was removed (null while live), and `tombstoned` says whether the
  removal wrote a digest tombstone. Every read, listing, referrers query and
  reference check filters on `removed_at IS NULL`.
- `oci_tags.removed_at` carries the removal time of the manifest that took the
  tag, so a restore brings back exactly the tags the removal took and a push of
  the tag to another image clears it.
- `oci_repo_blobs.hidden_at` is set when the removal leaves no live manifest of
  the repository naming the blob, and cleared when the blob is pushed or
  mounted again or the manifest is restored.
- `oci_blobs.touched_at` and `oci_repo_blobs.touched_at` are the clock of the
  garbage collector's grace period: the last push, link, mount or read.
- `oci_pending_deletes` queues the objects whose rows are gone until they are
  deleted from the bucket, so a failed delete is retried.
- The tombstones themselves are rows of `registry_tombstones` with ecosystem
  `docker`, the repository name as the name key and the digest as the version
  key. A removal writes a `removed` one in the same transaction, a restore
  deletes it, a purge makes it `purged` for good, and cleanup of untagged
  manifests writes none. They stay when the registry's rows are deleted.
- Manifest objects get a new key on every push (`<registry id>/oci/manifests/<hex>-<id>`),
  and a push of a digest the registry already holds deletes its own object, as
  for blobs, so no object is ever written twice under one key.

## Mirrors: catalog rows and cache entries

A mirror's cache entries and its catalog and image-metadata rows are keyed by
the mirror registry's id. The `upstream_id` columns of `cached_artifacts`,
`oci_image_tags`, `oci_manifest_entries`, `oci_image_config_history` and
`oci_helm_chart_metadata` hold that id for a Docker or Helm OCI mirror, and
carry no foreign key to it. Cache entries are stored under
`registry.Artifact{Ecosystem:"docker", UpstreamID:<registry id>,
RegistryID:<registry id>, Name:<repository>,
Path:"manifests/"+digest or "blobs/"+digest}.CacheKey()`, which names the id
once, so two mirrors of one upstream never share an entry.

## Docker Hub quota: not a Postgres table

The pull count (`quota.Ledger`: the last answer's `Limit`, `Remaining`,
`ResetAt` and `ObservedAt`, less the pulls counted out since, and the
sequence of reservations handed out and settled) lives in **Valkey**
(`enterprise/internal/quota/valkey`) or an in-memory map (`quota.MemStore`,
single-replica/test posture), never in Postgres: it is a short-lived,
best-effort count kept against Docker Hub's own signal. A mirror registry
with an upstream credential is keyed by
`"dockerhub-quota:credential:" + credentialID`; one without by
`"dockerhub-quota:anonymous:" + upstreamHost`, shared across tenants, because
the anonymous limit is per egress address. Anything else
keeps `"dockerhub-quota:" + tenantID + ":" + upstreamHost`. In Valkey a key's
count is the hash `{key}:ledger`, and, for an anonymous key, each tenant's
pulls over the trailing 6 hours (24 buckets of 15 minutes) and when it last
pulled or was refused are a field of the hash `{key}:share`; both expire when
the count's window and the share window run out. A lookup failure fails open.
The upstream rate-limit bucket follows the same split: per
`upstreamHost#credentialID` for a credentialed mirror, per upstream host
otherwise.

## Reservations and the ever-hosted record

Docker uses the shared reservation and ever-hosted tables, with the ecosystem
`docker`: a reservation is a lowercase repository-name prefix, and the record is
keyed by tenant and repository name. They are not Docker tables and are not
removed with a registry's `oci_*` rows. Two questions are answered from the
Docker tables: whether another hosted registry (of the tenant, or of the organization for an
organization-wide reservation) holds a
repository a prefix covers (a repository with any `oci_repo_manifests` row, live
or removed, holds its name; the query joins `tenants` for the organization), and
whether every manifest of a repository is purged (no `oci_repo_manifests` row of
it in any registry of the tenant, because a purge deletes the row).

## What goes with a registry

Removing a registry hides it; purging it deletes everything under
`<registry id>/` in the tenant's bucket and, through the registry purge hook,
every `oci_*` row of the registry.
