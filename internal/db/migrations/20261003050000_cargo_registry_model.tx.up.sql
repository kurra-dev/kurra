SET statement_timeout = 0;

-- Hosted Cargo crates belong to a hosted registry, not directly to a tenant.
-- The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS cargo_package_versions;
DROP TABLE IF EXISTS cargo_packages;

-- One row per crate of a registry. name_key is the form crates compare under
-- (lowercase, '_' read as '-'), the only key lookups use; name keeps the
-- spelling of the first publish, which the sparse index names the crate by.
CREATE TABLE cargo_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name        text NOT NULL,
    name_key    text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name_key)
);
CREATE INDEX idx_cargo_packages_tenant_key ON cargo_packages(tenant_id, name_key);

-- One row per published version. Immutable once ready except for yanked and
-- the removal columns: a published .crate is never overwritten. The row is
-- the claim on the version while the publish is pending; its content lives at
-- a key derived from content_digest (<registry-id>/cargo/blobs/sha256/<hex>).
CREATE TABLE cargo_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES cargo_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- Canonical form of version (internal/tombstones.CanonicalVersion), so
    -- "1.0.0+a" and "1.0.0+b" cannot both be published.
    version_key    text NOT NULL,
    -- The publish payload's metadata (deps, features, links, ...), kept
    -- verbatim so the index line is rebuilt from it on every read.
    metadata       jsonb NOT NULL DEFAULT '{}',
    content_digest text NOT NULL, -- sha256 of the .crate; the index line's cksum
    size_bytes     bigint NOT NULL,
    yanked         boolean NOT NULL DEFAULT false,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_cargo_package_versions_package ON cargo_package_versions(package_id);
CREATE INDEX idx_cargo_package_versions_registry ON cargo_package_versions(registry_id);
CREATE INDEX idx_cargo_package_versions_pending ON cargo_package_versions(pending_since) WHERE state = 'pending';
