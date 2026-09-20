SET statement_timeout = 0;

-- A tenant's configured apt repository upstream (Debian main, security
-- updates, a PPA, a vendor repo, ...). Unlike oci_upstreams, dispatch is
-- by URL path segment (slug), not by claimed hostname — apt's
-- sources.list URI accepts an arbitrary path prefix, so there's no
-- OCI-style forced-addressing constraint requiring a dedicated hostname
-- per upstream. Slug uniqueness is scoped to the tenant, not global, for
-- the same reason: no shared-namespace collision risk the way hostnames
-- have. See the apt ecosystem design.
CREATE TABLE apt_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

CREATE INDEX idx_apt_upstreams_tenant ON apt_upstreams(tenant_id);

-- upstream_credentials.upstream_id was FK'd to oci_upstreams only,
-- back when docker/helm were the sole multi-upstream ecosystems. apt is
-- a second, independent multi-upstream table, so upstream_id needs to
-- point at either one — Postgres has no cross-table FK, so the
-- constraint is dropped rather than widened. Referential integrity for
-- this column moves to the application layer: internal/credential's
-- store already scopes every lookup by (tenant_id, ecosystem,
-- upstream_id) together, so an orphaned row is inert (never matched by
-- ecosystem) rather than silently wrong. This also means a deleted OCI
-- or apt upstream no longer cascade-deletes its credential automatically
-- — internal/aptupstream and internal/upstream's own delete paths must
-- do that explicitly now. See the apt task list branch 5.
ALTER TABLE upstream_credentials
    DROP CONSTRAINT upstream_credentials_upstream_id_fkey;
