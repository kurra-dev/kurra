SET statement_timeout = 0;

DROP TABLE IF EXISTS cargo_package_versions;
DROP TABLE IF EXISTS cargo_packages;

CREATE TABLE cargo_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX idx_cargo_packages_tenant ON cargo_packages(tenant_id);

CREATE TABLE cargo_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES cargo_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX idx_cargo_package_versions_package ON cargo_package_versions(package_id);
