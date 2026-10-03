SET statement_timeout = 0;

DROP TABLE IF EXISTS nuget_package_versions;
DROP TABLE IF EXISTS nuget_packages;

CREATE TABLE nuget_packages (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    package_id   text NOT NULL,
    unlisted     boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, package_id)
);
CREATE INDEX idx_nuget_packages_tenant ON nuget_packages(tenant_id);

CREATE TABLE nuget_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES nuget_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    nuspec         jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX idx_nuget_package_versions_package ON nuget_package_versions(package_id);
