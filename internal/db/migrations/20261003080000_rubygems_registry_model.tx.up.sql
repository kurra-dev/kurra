SET statement_timeout = 0;

-- Hosted RubyGems gems belong to a hosted registry, not directly to a tenant.
-- The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS rubygems_package_versions;
DROP TABLE IF EXISTS rubygems_packages;

-- One row per gem of a registry. name_key is the lowercase form gem names are
-- compared under, the only key lookups use; name keeps the spelling of the
-- first push, which the compact index names the gem by.
CREATE TABLE rubygems_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name        text NOT NULL,
    name_key    text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name_key)
);
CREATE INDEX idx_rubygems_packages_tenant_key ON rubygems_packages(tenant_id, name_key);

-- One row per pushed version and platform. Immutable once ready except for
-- yanked and the removal columns: a pushed .gem is never overwritten. The row
-- is the claim on the version while the push is pending; its content lives at
-- a key derived from content_digest (<registry-id>/rubygems/blobs/sha256/<hex>).
CREATE TABLE rubygems_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES rubygems_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- "ruby" for a pure-ruby gem, else e.g. "x86_64-linux".
    platform       text NOT NULL DEFAULT 'ruby',
    -- Canonical form of version and platform
    -- (internal/tombstones.CanonicalVersion), so "1.0" and "1.0.0" cannot both
    -- be pushed for one platform.
    version_key    text NOT NULL,
    -- JSON array of {name, requirements}: runtime dependencies only, read from
    -- the pushed gem's own metadata.
    dependencies   jsonb NOT NULL DEFAULT '[]',
    ruby_version   text NOT NULL DEFAULT '',
    content_digest text NOT NULL, -- sha256 of the .gem; the info line's checksum
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (package_id, version, platform),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_rubygems_package_versions_package ON rubygems_package_versions(package_id);
CREATE INDEX idx_rubygems_package_versions_registry ON rubygems_package_versions(registry_id);
CREATE INDEX idx_rubygems_package_versions_pending ON rubygems_package_versions(pending_since) WHERE state = 'pending';
