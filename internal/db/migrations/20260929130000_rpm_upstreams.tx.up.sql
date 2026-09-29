SET statement_timeout = 0;

-- A tenant's configured yum/dnf repository upstream (EPEL, Fedora,
-- CentOS/RHEL, a vendor repo, ...). Same shape as apt_upstreams/
-- composer_upstreams (see those migrations' comments): dispatch is by
-- URL path segment (slug), not by claimed hostname — a yum/dnf
-- repository's baseurl has no OCI-style forced-addressing constraint,
-- so a tenant's (possibly several) configured upstreams are dispatched
-- by a path segment under one shared kurra host. Slug uniqueness is
-- scoped to the tenant, not global, for the same reason. See
-- the RPM ecosystem design.
CREATE TABLE rpm_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

CREATE INDEX idx_rpm_upstreams_tenant ON rpm_upstreams(tenant_id);

-- upstream_credentials.upstream_id already has no FK constraint (dropped
-- entirely by the apt_upstreams migration, since one column can't FK to
-- two different tables) — rpm_upstreams is a fourth independent
-- multi-upstream table sharing that same polymorphic, application-layer
-- enforced column. Nothing further to alter here.
