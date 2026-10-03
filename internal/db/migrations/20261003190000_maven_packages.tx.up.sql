SET statement_timeout = 0;

-- A tenant's own published Maven artifacts: kurra is the origin for these,
-- not a mirror of repo1.maven.org. A single Maven "version" is several
-- files (jar, pom, sources/javadoc jars, ...), each PUT independently by
-- `mvn deploy`, so the catalog has three levels.
CREATE TABLE IF NOT EXISTS maven_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    group_id    text NOT NULL,
    artifact_id text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, group_id, artifact_id)
);
CREATE INDEX IF NOT EXISTS idx_maven_packages_tenant ON maven_packages(tenant_id);

-- One row per deployed version, so maven-metadata.xml's version list
-- (server-built) can be produced without scanning maven_package_files.
CREATE TABLE IF NOT EXISTS maven_package_versions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id uuid NOT NULL REFERENCES maven_packages(id) ON DELETE CASCADE,
    version    text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
CREATE INDEX IF NOT EXISTS idx_maven_package_versions_package ON maven_package_versions(package_id);

-- One row per deployed file within a version (the jar, the pom, a
-- sources/javadoc jar, ...). `path` is the full Maven 2 layout path
-- relative to the repository root, also the registry.Artifact.Path segment
-- of the storage key. Checksums are always server-computed from the stored
-- bytes; a client's own `.sha1`/`.md5` PUT is accepted and discarded.
CREATE TABLE IF NOT EXISTS maven_package_files (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    version_id     uuid NOT NULL REFERENCES maven_package_versions(id) ON DELETE CASCADE,
    path           text NOT NULL,
    content_digest text NOT NULL, -- sha256 of the file; also its blob storage key
    sha1           text NOT NULL, -- Maven's own convention checksum, server-computed
    md5            text NOT NULL, -- likewise
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, path)
);
CREATE INDEX IF NOT EXISTS idx_maven_package_files_version ON maven_package_files(version_id);
