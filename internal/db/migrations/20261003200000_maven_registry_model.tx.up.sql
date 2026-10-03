SET statement_timeout = 0;

-- Hosted Maven artifacts belong to a hosted registry, not directly to a
-- tenant. The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS maven_package_files;
DROP TABLE IF EXISTS maven_package_versions;
DROP TABLE IF EXISTS maven_packages;

-- One row per groupId:artifactId of a registry. Both are literal: Maven
-- coordinates are case-sensitive and the layout path carries them as written.
CREATE TABLE maven_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    group_id    text NOT NULL,
    artifact_id text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- Moves forward on every change to what maven-metadata.xml shows; the
    -- document's lastUpdated is derived from it.
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, group_id, artifact_id)
);
CREATE INDEX idx_maven_packages_tenant_ga ON maven_packages(tenant_id, group_id, artifact_id);

-- One row per version directory. A new version is staged: none of its files
-- is served and metadata does not list it until the client that deployed it
-- commits it. lease_principal is the principal that holds the staged version
-- until lease_expires_at, so two pipelines cannot mix files of one version.
-- version_key is the canonical key versions are unique under; for a Maven
-- version it is the literal string, because 1.0 and 1.0.0 are different paths.
CREATE TABLE maven_package_versions (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id           uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id         uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id          uuid NOT NULL REFERENCES maven_packages(id) ON DELETE CASCADE,
    version             text NOT NULL,
    version_key         text NOT NULL,
    is_snapshot         boolean NOT NULL DEFAULT false,
    state               text NOT NULL DEFAULT 'staged' CHECK (state IN ('staged', 'ready', 'removed', 'purged')),
    lease_principal     text NOT NULL DEFAULT '',
    lease_expires_at    timestamptz,
    commit_requested_at timestamptz,
    published_at        timestamptz,
    removed_at          timestamptz,
    removed_by          text NOT NULL DEFAULT '',
    created_at          timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'ready' OR published_at IS NOT NULL),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_maven_package_versions_registry ON maven_package_versions(registry_id);

-- One row per timestamped build of a snapshot version. A build is the unit
-- that is committed and served, so a build in flight never mixes with the
-- previous one.
CREATE TABLE maven_snapshot_builds (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id           uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id         uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    version_id          uuid NOT NULL REFERENCES maven_package_versions(id) ON DELETE CASCADE,
    build_timestamp     text NOT NULL,
    build_number        integer NOT NULL,
    state               text NOT NULL DEFAULT 'staged' CHECK (state IN ('staged', 'ready')),
    lease_principal     text NOT NULL DEFAULT '',
    lease_expires_at    timestamptz,
    commit_requested_at timestamptz,
    published_at        timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'ready' OR published_at IS NOT NULL),
    UNIQUE (version_id, build_timestamp, build_number)
);
CREATE INDEX idx_maven_snapshot_builds_version ON maven_snapshot_builds(version_id);

-- One row per file of a version. path is the repository-relative layout path.
-- The row is the claim on the path while the bytes are written (state
-- pending; claim_token names the request that holds it); the content lives at
-- a key derived from content_digest (<registry-id>/maven/blobs/sha256/<hex>).
-- Checksum sidecars are not rows: the digests are computed from the bytes.
CREATE TABLE maven_package_files (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    version_id     uuid NOT NULL REFERENCES maven_package_versions(id) ON DELETE CASCADE,
    build_id       uuid REFERENCES maven_snapshot_builds(id) ON DELETE CASCADE,
    path           text NOT NULL,
    kind           text NOT NULL CHECK (kind IN ('content', 'signature', 'sigstore')),
    state          text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'complete')),
    content_digest text NOT NULL, -- sha256, hex
    sha1           text NOT NULL,
    md5            text NOT NULL,
    sha512         text NOT NULL,
    size_bytes     bigint NOT NULL,
    -- Result of verifying a signature file against the registry's keys.
    sig_state      text NOT NULL DEFAULT 'unverified' CHECK (sig_state IN ('unverified', 'valid', 'invalid')),
    claimed_by     text NOT NULL DEFAULT '',
    claimed_at     timestamptz NOT NULL DEFAULT now(),
    claim_token    text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, path)
);
CREATE INDEX idx_maven_package_files_registry ON maven_package_files(registry_id);
CREATE INDEX idx_maven_package_files_build ON maven_package_files(build_id) WHERE build_id IS NOT NULL;
CREATE INDEX idx_maven_package_files_pending ON maven_package_files(claimed_at) WHERE state = 'pending';

-- Plugin prefix entries of a group, from the group-level maven-metadata.xml
-- clients upload when they deploy a Maven plugin.
CREATE TABLE maven_group_plugins (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    group_id    text NOT NULL,
    prefix      text NOT NULL,
    artifact_id text NOT NULL,
    name        text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, group_id, prefix)
);
