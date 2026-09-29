# rpm: data model

```mermaid
erDiagram
    TENANTS ||--o{ RPM_UPSTREAMS : owns
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure, per upstream"
    RPM_UPSTREAMS ||--o{ RPM_PACKAGES : "published kind only"

    RPM_UPSTREAMS {
        uuid id PK
        uuid tenant_id FK
        text name
        text slug UK "unique per tenant, not global — matched against the request path"
        text upstream_base "the real repo's base URL, e.g. https://download.fedoraproject.org/pub/epel/9/Everything/x86_64"
        text kind "mirror (default) or published"
        timestamptz created_at
    }
    RPM_PACKAGES {
        uuid id PK
        uuid tenant_id FK
        uuid upstream_id FK "ON DELETE CASCADE"
        text name
        int epoch
        text version
        text release
        text arch
        text summary
        text description
        text license
        timestamptz build_time
        bigint size_installed
        jsonb provides "[{name, flags, epoch, version, release}]"
        jsonb requires "same shape; rpmlib() entries filtered at upload"
        text content_digest "sha256 of the .rpm"
        bigint size_bytes
        timestamptz created_at
    }
    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "rpm"
        text upstream_id "scoped to one rpm_upstreams row"
        text scheme "bearer / basic / raw"
        bytea secret_encrypted "AES-256-GCM"
    }
```

`rpm_upstreams` is deliberately a separate table/package
(`internal/rpmupstream`) from `oci_upstreams`, `apt_upstreams` and
`composer_upstreams`. Same differences from `oci_upstreams` as apt:

- **No `registry_hostname_claims` row.** Dispatch is by URL path segment,
  so a plain `UNIQUE (tenant_id, slug)` is enough.
- **`upstream_credentials.upstream_id` has no DB-level FK** (polymorphic
  across the multi-upstream tables); an orphaned row is inert, and the
  delete handler cleans up explicitly (`deleteOrphanedUpstreamCredential`).

`kind` is added by a later migration with `CHECK (kind IN ('mirror',
'published'))`; existing rows are mirrors.

`rpm_packages` (enterprise) is a **flat table of NEVRA rows**, not a
package-plus-versions split like `composer_packages`/Go modules: RPM's
`primary.xml` lists every name+epoch+version+release+arch as its own
`<package>`. `UNIQUE (upstream_id, name, epoch, version, release, arch)`
enforces immutability (the 409). Unlike `upstream_credentials`, it has a
real FK to `rpm_upstreams` with cascade delete. `provides`/`requires` are
extracted once at upload from the RPM header and rendered into
`primary.xml` on every read.

Cached mirror bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"rpm", UpstreamID:<rpm_upstreams.id>,
Name:<name, if parsed>, Version:<version-release, if parsed>,
Path:<full repo-relative path>}.CacheKey()`. `UpstreamID` keeps two
upstreams' identical-looking paths from colliding in storage or in the
per-upstream rate limiter (`Adapter.UpstreamHost()` implements
`cache.upstreamHoster`). Checksum-named `repodata/` files have no
natural `Name`, same as apt's `by-hash`.

Published `.rpm` bytes live in the same store under
`Artifact{Ecosystem:"rpm-published", UpstreamID, Name,
Version:"{version}-{release}.{arch}", Path:"rpm"}`, kept separate from
the mirror ecosystem so a tenant's own packages never share keys with
cached upstream bytes. Usage for them is recorded under `rpm-published`.
