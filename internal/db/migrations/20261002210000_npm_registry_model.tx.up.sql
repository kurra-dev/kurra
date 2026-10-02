SET statement_timeout = 0;

-- Hosted npm packages belong to a hosted registry, not directly to a tenant.
-- The earlier tables held only disposable data and are replaced.
DROP TABLE IF EXISTS npm_package_versions;
DROP TABLE IF EXISTS npm_packages;

CREATE TABLE npm_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    name        text NOT NULL,
    -- {"latest": "1.2.0", "next": "2.0.0-beta.1", ...}: npm's dist-tag
    -- convention, set from a publish payload or the dist-tag endpoints.
    dist_tags   jsonb NOT NULL DEFAULT '{}',
    -- Counts the writes to the package and its versions, bumped in the
    -- same transaction as each write.
    rev         bigint NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name)
);
CREATE INDEX idx_npm_packages_tenant_name ON npm_packages(tenant_id, name);

-- One row per published version. Immutable once created except for
-- deprecated and the removal columns: a published tarball is never
-- overwritten.
CREATE TABLE npm_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES npm_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- Canonical form of version (internal/tombstones.CanonicalVersion), so
    -- "1.0.0" and "v1.0.0" cannot both be published.
    version_key    text NOT NULL,
    -- The version's manifest as the publish payload sent it, minus "dist",
    -- which is always derived from the stored tarball bytes below.
    manifest       jsonb NOT NULL,
    content_digest text NOT NULL, -- sha256 of the tarball
    shasum         text NOT NULL, -- sha1 hex, npm's legacy dist.shasum
    integrity      text NOT NULL, -- sha512 SRI ("sha512-...")
    size_bytes     bigint NOT NULL,
    deprecated     text NOT NULL DEFAULT '', -- deprecation message; '' = not deprecated
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_npm_package_versions_package ON npm_package_versions(package_id);
CREATE INDEX idx_npm_package_versions_registry ON npm_package_versions(registry_id);
