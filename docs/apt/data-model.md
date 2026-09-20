# apt — data model

```mermaid
erDiagram
    TENANTS ||--o{ APT_UPSTREAMS : owns
    TENANTS ||--o{ UPSTREAM_CREDENTIALS : "may configure, per upstream"

    APT_UPSTREAMS {
        uuid id PK
        uuid tenant_id FK
        text name
        text slug UK "unique per tenant, not global — matched against the request path"
        text upstream_base "the real repo's base URL, e.g. https://deb.debian.org/debian"
        timestamptz created_at
    }
    UPSTREAM_CREDENTIALS {
        uuid id PK
        uuid tenant_id FK
        text ecosystem "apt"
        text upstream_id "scoped to one apt_upstreams row, unlike the 7 fixed-upstream ecosystems"
        text scheme "bearer / basic / raw"
        bytea secret_encrypted "AES-256-GCM"
    }
```

`apt_upstreams` is deliberately a separate table/package
(`internal/aptupstream`) from `oci_upstreams`
(`internal/upstream`), not a generalization of it — see
the apt ecosystem design's "why a new package instead of
generalizing" section. The two structural differences from
`oci_upstreams`:

- **No `registry_hostname_claims` row.** apt is dispatched by URL path
  segment, not by matching the request's `Host` header, so there's no
  cross-table hostname-uniqueness ledger to coordinate with — a plain
  `UNIQUE (tenant_id, slug)` constraint on `apt_upstreams` itself is
  enough.
- **`upstream_credentials.upstream_id` has no DB-level FK at all**
  (dropped in the `apt_upstreams` migration) — it used to `REFERENCES
  oci_upstreams(id) ON DELETE CASCADE`, back when OCI was the only
  multi-upstream ecosystem, but one column can't FK to two different
  tables. It's polymorphic now: `apt_upstreams.id` or `oci_upstreams.id`
  depending on `ecosystem`, with referential integrity enforced at the
  application layer via `internal/credential`'s own
  `(tenant_id, ecosystem, upstream_id)`-scoped lookups (an orphaned row
  is inert — never matched by ecosystem — rather than silently wrong).
  **Real consequence**: deleting an upstream (apt or OCI) no longer
  cascade-deletes its credential at the DB level — both delete handlers
  do it explicitly now (`deleteOrphanedUpstreamCredential`, best-effort,
  logged not fatal). This was a real, live bug on OCI's existing delete
  handler until it was fixed alongside apt's own — see
  the apt task list branch 5.

Cached bytes live in `storage.Store`, keyed by
`registry.Artifact{Ecosystem:"apt", UpstreamID:<apt_upstreams.id>,
Name:<pkg, if parsed>, Version:<version, if parsed>,
Path:<full dists/... or pool/... path>}.CacheKey()`.

`UpstreamID` is what lets two tenants' (or one tenant's own multiple)
apt upstreams share the `"apt"` ecosystem label without colliding in
storage or in the per-upstream rate limiter — same mechanism OCI's
`docker`/`helm` labels already rely on
(`internal/registry/apt.Adapter.UpstreamHost()` implements
`cache.upstreamHoster` for exactly this reason).

`by-hash` artifacts (an index file, not a package) have no natural
`Name` — `CacheKey()` was fixed to omit an empty `Name` segment the same
way it already omitted an empty `Version` (OCI's own case), after a
literal `"//"` in the resulting storage key 400'd a real S3-compatible
backend's `HeadObject` instead of the plain 404 an uncached key should
produce. Caught live against `deb.debian.org` through a real `dev-up`
stack, not by a unit test against a fake store — see
the apt ecosystem design's "a real bug this surfaced" section.
