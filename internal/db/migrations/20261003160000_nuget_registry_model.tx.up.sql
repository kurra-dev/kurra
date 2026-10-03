SET statement_timeout = 0;

-- Hosted NuGet packages belong to a hosted registry, not directly to a
-- tenant. The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS nuget_package_versions;
DROP TABLE IF EXISTS nuget_packages;

-- One row per package of a registry. package_key is the lowercase form ids
-- are compared under, the only key lookups use (NuGet ids are
-- case-insensitive); display_id keeps the spelling of the first push.
CREATE TABLE nuget_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_key text NOT NULL,
    display_id  text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, package_key)
);
CREATE INDEX idx_nuget_packages_tenant_key ON nuget_packages(tenant_id, package_key);

-- One row per pushed version. A version never changes once ready except for
-- listed and the removal columns: a pushed .nupkg is never overwritten. The
-- row is the claim on the version while the push is pending; its content
-- lives at a key derived from content_digest
-- (<registry-id>/nuget/blobs/sha256/<hex>).
CREATE TABLE nuget_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES nuget_packages(id) ON DELETE CASCADE,
    -- The version as the package's .nuspec spells it.
    version        text NOT NULL,
    -- Canonical form (internal/tombstones.CanonicalVersion): leading zeros and
    -- a zero fourth part dropped, label lowercased, build metadata ignored.
    -- Flat-container URLs use it, and "1.0" and "1.0.0" cannot both be pushed.
    version_key    text NOT NULL,
    -- SemVer 2.0.0 only: a dotted release label, build metadata, or a
    -- dependency range bound that is one.
    is_semver2     boolean NOT NULL DEFAULT false,
    -- Unlisted versions stay downloadable by exact version but leave search.
    listed         boolean NOT NULL DEFAULT true,
    nuspec_xml     text NOT NULL,
    -- The nuspec fields registration and search serve (authors, description,
    -- tags, dependency groups, package types, ...).
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL, -- sha256 of the .nupkg, hex
    package_hash   text NOT NULL, -- sha512 of the .nupkg, base64 (registration packageHash)
    size_bytes     bigint NOT NULL,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_nuget_package_versions_package ON nuget_package_versions(package_id);
CREATE INDEX idx_nuget_package_versions_registry ON nuget_package_versions(registry_id);
CREATE INDEX idx_nuget_package_versions_pending ON nuget_package_versions(pending_since) WHERE state = 'pending';
