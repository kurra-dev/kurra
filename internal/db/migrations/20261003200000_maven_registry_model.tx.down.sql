SET statement_timeout = 0;

DROP TABLE IF EXISTS maven_group_plugins;
DROP TABLE IF EXISTS maven_package_files;
DROP TABLE IF EXISTS maven_snapshot_builds;
DROP TABLE IF EXISTS maven_package_versions;
DROP TABLE IF EXISTS maven_packages;

CREATE TABLE maven_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    group_id    text NOT NULL,
    artifact_id text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, group_id, artifact_id)
);
CREATE INDEX idx_maven_packages_tenant ON maven_packages(tenant_id);

CREATE TABLE maven_package_versions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id uuid NOT NULL REFERENCES maven_packages(id) ON DELETE CASCADE,
    version    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX idx_maven_package_versions_package ON maven_package_versions(package_id);

CREATE TABLE maven_package_files (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id     uuid NOT NULL REFERENCES maven_package_versions(id) ON DELETE CASCADE,
    path           text NOT NULL,
    content_digest text NOT NULL,
    sha1           text NOT NULL,
    md5            text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, path)
);
CREATE INDEX idx_maven_package_files_version ON maven_package_files(version_id);
