SET statement_timeout = 0;

DROP TABLE IF EXISTS npm_package_versions;
DROP TABLE IF EXISTS npm_packages;

CREATE TABLE npm_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    dist_tags  jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX idx_npm_packages_tenant ON npm_packages(tenant_id);

CREATE TABLE npm_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES npm_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    manifest       jsonb NOT NULL,
    content_digest text NOT NULL,
    shasum         text NOT NULL,
    integrity      text NOT NULL,
    size_bytes     bigint NOT NULL,
    deprecated     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX idx_npm_package_versions_package ON npm_package_versions(package_id);
