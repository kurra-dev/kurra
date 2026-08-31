# Helm — data model

Five tables are relevant to Helm, two of them (`oci_upstreams`,
`registry_hostname_claims`) shared with Docker/OCI and not Helm-specific
on their own.

```mermaid
erDiagram
    TENANTS ||--o{ HELM_REGISTRIES : owns
    TENANTS ||--o{ OCI_UPSTREAMS : owns
    HELM_REGISTRIES ||--o{ HELM_CHART_TAGS : "OCI tag index"
    HELM_REGISTRIES ||--o{ HELM_CHARTS : "classic catalog"
    HELM_REGISTRIES |o--|| REGISTRY_HOSTNAME_CLAIMS : "claims (write-path only)"
    OCI_UPSTREAMS |o--|| REGISTRY_HOSTNAME_CLAIMS : "claims (write-path only)"

    TENANTS {
        uuid id PK
        int max_upstreams "shared quota: mirrors + virtual registries"
    }
    HELM_REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text name
        text hostname UK "matched against request Host"
        timestamptz created_at
    }
    HELM_CHART_TAGS {
        uuid id PK
        uuid registry_id FK
        text repository
        text tag
        text digest "sha256:... of the manifest"
        text media_type
        bigint size_bytes
        timestamptz updated_at
    }
    HELM_CHARTS {
        uuid id PK
        uuid registry_id FK
        text name
        text version
        text content_digest "sha256:... of the .tgz; also its blob storage key"
        bigint size_bytes
        text app_version
        text description
        jsonb metadata "rest of Chart.yaml, re-embedded into index.yaml"
        timestamptz created_at
        timestamptz updated_at
    }
    REGISTRY_HOSTNAME_CLAIMS {
        text hostname PK
        uuid tenant_id FK
        timestamptz created_at
    }
    OCI_UPSTREAMS {
        uuid id PK
        uuid tenant_id FK
        text name
        text hostname UK
        text upstream_host "the real registry, e.g. registry-1.docker.io"
        text ecosystem "docker or helm — not a routing key, just a label"
        timestamptz created_at
    }
```

## Reading this

- `helm_registries` and `oci_upstreams` are the two tables that own a
  hostname. `UNIQUE(hostname)` on each stops a collision *within* one
  table; `registry_hostname_claims` is what stops a collision *across*
  them (Postgres can't express a `UNIQUE` constraint spanning two
  tables). It's a write-path-only ledger — `NewHostRouter`'s per-request
  lookup never queries it, only `CreateRegistry`/`CreateUpstream`/their
  `Delete` counterparts touch it, transactionally with the row they're
  claiming or releasing a hostname for. A given hostname is claimed by
  at most one of `helm_registries` or `oci_upstreams` at a time — the
  diagram shows both relationships because either table *can* be the
  claimant, not because one hostname claim links to both simultaneously.
- `helm_chart_tags` is `enterprise/manifesttag`'s table — it's the
  tag→digest index a virtual registry needs because, unlike a mirror, it
  has no real upstream to defer tag resolution to live. One row per
  `(registry_id, repository, tag)`; re-pushing a tag overwrites it, same
  "repointing is normal" posture chart versions get.
- `helm_charts` is the classic `index.yaml` catalog, one row per
  `(registry_id, name, version)`. `metadata` holds the full parsed
  `Chart.yaml` (keywords, maintainers, home, icon, dependencies, ...) so
  `GET /index.yaml` can re-embed it without `enterprise/helmchart` tracking
  every possible `Chart.yaml` field.
- Neither catalog table stores chart bytes — `content_digest` /
  `digest` are storage keys, not foreign keys to a DB row. The actual
  blob lives in `storage.Store` (local disk, S3, or a tenant's own
  bucket) under a key built from `registry.Artifact{Ecosystem: "helm",
  Name, Path: "blobs/"+digest or "manifests/"+digest, UpstreamID:
  registryID}`. `Name` is what makes classic and OCI storage keys
  independent for the same chart content — classic scopes by chart name,
  OCI scopes by repository path — which is why syncing the two catalogs
  (see [flows.md](flows.md)) writes the bytes to *both* keys rather than
  pointing one catalog at the other's.
- An `oci_upstreams` row's `ecosystem` column (`"docker"` or `"helm"`)
  is a caching/metering label, not a routing key — `internal/api/
  oci.go`'s handlers are identical either way. It has no Helm-specific
  columns; a mirror only ever proxies OCI wire traffic, never classic.
