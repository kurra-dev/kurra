# NuGet: data model

A mirror's only per-tenant state is its registry row (`upstream_url`, the URL of
the upstream's service index, and an optional `upstream_credential_id`), as for
[npm](../npm/data-model.md). A hosted registry owns packages and versions, both
scoped by tenant and registry.

```mermaid
erDiagram
    TENANTS ||--o{ REGISTRIES : owns
    REGISTRIES ||--o{ NUGET_PACKAGES : "hosted registry has"
    NUGET_PACKAGES ||--o{ NUGET_PACKAGE_VERSIONS : has

    NUGET_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        text package_key "lowercase id; UNIQUE with registry_id"
        text display_id "spelling of the first push"
        bigint revision "counts every change a document shows; the ETag derives from it"
        timestamptz updated_at "moves forward at least a second per change"
    }

    NUGET_PACKAGE_VERSIONS {
        uuid id PK
        uuid tenant_id FK
        uuid registry_id FK
        uuid package_id FK
        text version "as the nuspec spells it"
        text version_key "canonical, lowercase; UNIQUE with package_id"
        bool is_semver2
        bool listed
        jsonb deprecation "reasons, message and alternate package; null when not deprecated"
        timestamptz published_at "when the version became ready"
        text nuspec_xml "the pushed nuspec"
        jsonb metadata "authors, description, tags, dependency groups, ..."
        text content_digest "sha256 hex of the .nupkg = blob key"
        text package_hash "sha512 base64"
        bigint size_bytes
        text state "pending, ready, removed, purged"
        timestamptz pending_since "set while pending"
    }

    REGISTRIES {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "nuget"
        text kind "mirror or hosted"
        text slug "unique per tenant and ecosystem, immutable"
        text upstream_url "mirrors only: the upstream's service index"
        uuid upstream_credential_id "mirrors only, optional"
    }
```

A package's `revision` is incremented, with `updated_at`, in the transaction of
every push that becomes ready and of every list, unlist, deprecation or
clearing of it that changes something; the validators of a package's documents
derive from it. `listed` and `deprecation` are flags on a ready version: neither
removes it, tombstones it or schedules it for purge.

`removed_at` and `removed_by` are set on a removed version, and a restore clears
them. A purge keeps the row as `purged` and deletes the `.nupkg` unless another
non-purged row of the registry has the same `content_digest`. A pending row older
than `KURRA_NUGET_PENDING_GRACE` is deleted by the reaper job.

A version row is the claim on its canonical version while a push is pending;
reads (flat container, registration, search) see only `ready` rows. A package row
with no ready version is not found. Removal states (`removed`, `purged`) block a
new push of the version, in any spelling, through the row and through the
permanent record in `registry_tombstones` (keyed on the canonical id and
version).

Three more tables are not NuGet-specific and are shared with the other
ecosystems (`internal/reservations`): `registry_reserved_names` (per-registry
reservations, unique across the organisation), `ever_hosted_names` (primary key
tenant, ecosystem, name; the first registry that pushed it) and
`shadow_public_overrides` (primary key tenant, ecosystem, name; `override_by`,
`override_at`). The NuGet name in the last two is the lowercase id, and a
reservation is a lowercase prefix. `nugetpackage.Store` answers the two NuGet
questions those need: `AllVersionsPurged(tenant, id)` (true when no version of the
package in any of the tenant's registries is in a state other than `purged`, or
there is no row) and `FindHostedName` (a package whose `package_key` matches
reservation globs in another hosted registry (of the tenant, or of the
organisation for an organization-wide reservation) that still has a
non-purged version). Both are registered per ecosystem in `cmd/kurra`
(`reservations.PurgeCheckers`, `reservations.HostedNameFinders`). The NuGet prober
(`internal/nugethosted.Prober`) and `catalog.PrefixChecker` (is anything cached
under a mirror's key prefix, here `<registry-id>/nuget/<registry-id>/<id>/`) back
the guardrail's cache fallback.

Package bytes live in `storage.Store` at
`<registry-id>/nuget/blobs/sha256/<content_digest>`, under the registry's storage
prefix, so removing a registry deletes them with one prefix delete and the same
bytes pushed to two registries are two objects. A mirror's cached bytes are
stored at `<registry-id>/` followed by the cache key of
`registry.Artifact{Ecosystem:"nuget", RegistryID:<registry id>, Name:<id,
lowercased>, Version:<version, lowercased>, Path:<version>/<filename>}`, under
the same registry prefix, so removing a mirror removes its cache with one prefix
delete. Its last-good metadata copies (service index, version lists, registration
documents) are kept in memory per tenant and registry for stale serving.
