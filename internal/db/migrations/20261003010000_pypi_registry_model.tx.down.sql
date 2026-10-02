SET statement_timeout = 0;

DROP TABLE IF EXISTS pypi_package_files;
DROP TABLE IF EXISTS pypi_releases;
DROP TABLE IF EXISTS pypi_packages;

CREATE TABLE pypi_packages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    normalized_name text NOT NULL,
    display_name    text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, normalized_name)
);
CREATE INDEX idx_pypi_packages_tenant ON pypi_packages(tenant_id);

CREATE TABLE pypi_package_files (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES pypi_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    filename       text NOT NULL,
    filetype       text NOT NULL,
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, filename)
);
CREATE INDEX idx_pypi_package_files_package ON pypi_package_files(package_id);
