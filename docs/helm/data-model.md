# Helm: data model

A hosted Helm registry is a row of `registries` (see the registries model) whose
charts are OCI artifacts in the hosted OCI engine's `oci_*` tables, plus two
tables of its own that carry what the engine does not know about a chart.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ HELM_CHART_REPOS : "chart name -> repository"
    REGISTRIES ||--o{ HELM_CHART_VERSIONS : "accepted pushes"
    REGISTRIES ||--o{ OCI_REPOS : "engine metadata"
    OCI_REPOS ||--o{ OCI_TAGS : ""
    OCI_REPOS ||--o{ OCI_REPO_MANIFESTS : ""
    HELM_CHART_VERSIONS }o--|| OCI_REPO_MANIFESTS : "manifest_digest in repo"
    REGISTRIES ||--o{ REGISTRY_TOMBSTONES : "removed chart versions"

    HELM_CHART_REPOS {
        uuid tenant_id FK
        uuid registry_id FK
        text chart_name PK "with registry_id"
        text repo "the one repository the name lives in"
        timestamptz created_at
    }
    HELM_CHART_VERSIONS {
        uuid tenant_id FK
        uuid registry_id FK "PK with repo and manifest_digest"
        text chart_name
        text version "as published"
        text version_key "canonical: build metadata dropped"
        text repo
        text tag "the version, + written as _"
        text manifest_digest
        text chart_digest "sha256 of the chart archive layer"
        bigint chart_size
        text prov_digest "empty without provenance"
        jsonb metadata "the chart's own metadata (its config blob)"
        timestamptz pushed_at
    }
    REGISTRY_TOMBSTONES {
        uuid registry_id FK
        text ecosystem "helm"
        text name_key "chart name"
        text version_key "canonical version"
        text kind "removed or purged"
    }
```

Every table carries `tenant_id` and `registry_id`, and rows go with the registry.

## Reading this

- **The engine holds the charts.** A chart pushed with `helm push`, or uploaded
  to the classic repository, is a manifest with the Helm config media type, a
  config blob (the chart's metadata as JSON), a chart layer and an optional
  provenance layer, in the `oci_*` tables described in
  [docs/docker/data-model.md](../docker/data-model.md). Blob and manifest bytes
  live in the tenant's bucket under the registry's key prefix, so deleting a
  registry is a prefix delete.
- `helm_chart_repos` binds a chart name to its repository on the first push.
  The primary key is `(registry_id, chart_name)`, so a second repository for the
  name cannot be recorded.
- `helm_chart_versions` has one row per accepted push of a version, recorded once
  its tag points at the manifest. Pushing the same chart again with another
  manifest (a new creation time, or with provenance) adds a row with the same
  `chart_digest`; a push with another `chart_digest` for the version is refused.
  The rows feed the immutability rules and the repository index: the index lists,
  per `(chart_name, version_key)`, the newest row whose tag still points at its
  manifest and whose manifest is not removed, **joined to the engine's live tags**,
  so a removal (which marks the manifest and its tags removed) takes a version
  out of the index and a restore puts it back, with no write to these tables.
- **`registry_tombstones`** holds a removed version under the registry, the
  ecosystem `helm`, the chart name and the canonical version, regardless of
  repository or manifest. Removal writes `removed`, a restore deletes it, a purge
  makes it `purged` for good. The engine's own digest tombstones are not used for
  Helm, because the manifest digest of an unchanged chart changes with every
  push.
- Reservations and the ever-hosted record live in `registry_reserved_names` and
  `ever_hosted_names`, keyed by the chart name.

## Mirrors

A mirror has no tables of its own. Its cached charts are catalog rows
(`cached_artifacts`, ecosystem `helm`, name and version of the chart) whose bytes
sit under the registry's key prefix. A classic mirror also keeps, next to each
chart it cached, one small JSON record at
`<registry id>/helm-entries/<chart>/<version>.json` with the chart's index entry
(rewritten to the registry's own chart route), the URL it was fetched from, the
digest the index gave and `digest_verified` (false when the index gave none and
the bytes were cached unchecked). The records feed the merged index of a mirror
with `merge_pruned_versions`, and go with the registry's prefix.

## What goes with a registry

Purging a registry (after its retention period) deletes its storage prefix, then
its `helm_chart_*` rows and its `oci_*` rows. The `registries` row, its slug and
the tombstones stay, so the slug is never reused.
