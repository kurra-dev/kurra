SET statement_timeout = 0;

DROP TABLE IF EXISTS rpm_snapshots;
DROP TABLE IF EXISTS rpm_repo_state;
DROP TABLE IF EXISTS rpm_packages;

CREATE TABLE rpm_packages (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id    uuid NOT NULL REFERENCES rpm_upstreams(id) ON DELETE CASCADE,
    name           text NOT NULL,
    epoch          integer NOT NULL DEFAULT 0,
    version        text NOT NULL,
    release        text NOT NULL,
    arch           text NOT NULL,
    summary        text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    license        text NOT NULL DEFAULT '',
    build_time     timestamptz,
    size_installed bigint NOT NULL DEFAULT 0,
    provides       jsonb NOT NULL DEFAULT '[]',
    requires       jsonb NOT NULL DEFAULT '[]',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (upstream_id, name, epoch, version, release, arch)
);

CREATE INDEX idx_rpm_packages_tenant ON rpm_packages(tenant_id);
CREATE INDEX idx_rpm_packages_upstream ON rpm_packages(upstream_id);
