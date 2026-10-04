SET statement_timeout = 0;

-- Recreates the empty tables; the upstreams they held are not restored.
CREATE TABLE IF NOT EXISTS apt_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);
CREATE INDEX IF NOT EXISTS idx_apt_upstreams_tenant ON apt_upstreams(tenant_id);

CREATE TABLE IF NOT EXISTS composer_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    kind          text NOT NULL DEFAULT 'mirror',
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug),
    CONSTRAINT composer_upstreams_kind_check CHECK (kind IN ('mirror', 'published'))
);
CREATE INDEX IF NOT EXISTS idx_composer_upstreams_tenant ON composer_upstreams(tenant_id);

CREATE TABLE IF NOT EXISTS rpm_upstreams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id     uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name          text NOT NULL,
    slug          text NOT NULL,
    upstream_base text NOT NULL,
    kind          text NOT NULL DEFAULT 'mirror',
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug),
    CONSTRAINT rpm_upstreams_kind_check CHECK (kind IN ('mirror', 'published'))
);
CREATE INDEX IF NOT EXISTS idx_rpm_upstreams_tenant ON rpm_upstreams(tenant_id);
