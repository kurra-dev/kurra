SET statement_timeout = 0;

-- A tenant's configured Composer repository upstream (Packagist itself,
-- a private Packagist instance, a Satis-generated static repo, ...).
-- Same shape as apt_upstreams (see that migration's comment): dispatch
-- is by URL path segment (slug), not by claimed hostname — Composer's
-- repository URL has no OCI-style forced-addressing constraint, so a
-- tenant's (possibly several) configured upstreams are dispatched by a
-- path segment under one shared kurra host. Slug uniqueness is scoped to
-- the tenant, not global, for the same reason. See
-- the Composer ecosystem design.
CREATE TABLE composer_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

CREATE INDEX idx_composer_upstreams_tenant ON composer_upstreams(tenant_id);

-- upstream_credentials.upstream_id already has no FK constraint (dropped
-- entirely by the apt_upstreams migration, since one column can't FK to
-- two different tables) — composer_upstreams is a third independent
-- multi-upstream table sharing that same polymorphic, application-layer
-- enforced column. Nothing further to alter here.
