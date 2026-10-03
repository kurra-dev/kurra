SET statement_timeout = 0;

-- A tenant's own published Terraform modules: kurra is the origin for
-- these, not a mirror of registry.terraform.io. The module registry
-- protocol has no public write API, so modules arrive through an admin
-- upload endpoint, and are addressed the same three-part way the read
-- protocol is (namespace/name/system, e.g. "acme/vpc/aws").
-- IF NOT EXISTS because a database that predates this migration already has
-- these tables.
CREATE TABLE IF NOT EXISTS terraform_module_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    namespace  text NOT NULL,
    name       text NOT NULL,
    system     text NOT NULL, -- target provider, e.g. "aws"
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, namespace, name, system)
);
CREATE INDEX IF NOT EXISTS idx_terraform_module_packages_tenant ON terraform_module_packages(tenant_id);

-- One row per uploaded version, immutable once uploaded.
CREATE TABLE IF NOT EXISTS terraform_module_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES terraform_module_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    content_digest text NOT NULL, -- sha256 of the archive; also its blob storage key
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX IF NOT EXISTS idx_terraform_module_package_versions_package ON terraform_module_package_versions(package_id);
