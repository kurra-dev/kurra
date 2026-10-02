SET statement_timeout = 0;

DROP TABLE IF EXISTS rubygems_package_versions;
DROP TABLE IF EXISTS rubygems_packages;

CREATE TABLE rubygems_packages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);

CREATE TABLE rubygems_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES rubygems_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    platform       text NOT NULL DEFAULT 'ruby',
    dependencies   jsonb NOT NULL DEFAULT '[]',
    ruby_version   text NOT NULL DEFAULT '',
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version, platform)
);
