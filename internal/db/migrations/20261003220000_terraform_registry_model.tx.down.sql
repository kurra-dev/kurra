SET statement_timeout = 0;

DROP TABLE IF EXISTS terraform_provider_packages;
DROP TABLE IF EXISTS terraform_provider_versions;
DROP TABLE IF EXISTS terraform_providers;
DROP TABLE IF EXISTS terraform_module_package_versions;
DROP TABLE IF EXISTS terraform_module_packages;

CREATE TABLE terraform_module_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    namespace  text NOT NULL,
    name       text NOT NULL,
    system     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, namespace, name, system)
);
CREATE INDEX idx_terraform_module_packages_tenant ON terraform_module_packages(tenant_id);

CREATE TABLE terraform_module_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES terraform_module_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX idx_terraform_module_package_versions_package ON terraform_module_package_versions(package_id);
