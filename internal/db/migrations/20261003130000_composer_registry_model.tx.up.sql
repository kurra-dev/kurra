SET statement_timeout = 0;

-- Hosted Composer packages belong to a hosted registry, not to a tenant's
-- upstream row. The tables held only disposable data and are replaced.
DROP TABLE IF EXISTS composer_package_versions;
DROP TABLE IF EXISTS composer_packages;

-- One row per package of a registry. vendor and name are the two halves of
-- Composer's "vendor/name", stored lowercase as the package grammar requires.
CREATE TABLE composer_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    vendor      text NOT NULL,
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, vendor, name)
);
CREATE INDEX idx_composer_packages_tenant ON composer_packages(tenant_id);

-- One row per uploaded version. A version never changes once ready: the row
-- is the claim on the version while the upload is pending, and its zip lives
-- at a key derived from content_digest
-- (<registry-id>/composer/blobs/sha256/<hex>). composer_json is the
-- package's own composer.json, parsed at upload, so a metadata read never
-- opens the zip.
CREATE TABLE composer_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    package_id     uuid NOT NULL REFERENCES composer_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- version_normalized: "1.0.0" and "v1.0.0" share one key, so they cannot
    -- both be published.
    version_key    text NOT NULL,
    -- A branch version (dev-main, 2.x-dev), served in the ~dev document.
    dev            boolean NOT NULL DEFAULT false,
    composer_json  jsonb NOT NULL,
    content_digest text NOT NULL, -- sha256 of the zip
    content_sha1   text NOT NULL DEFAULT '', -- the dist shasum Composer verifies
    size_bytes     bigint NOT NULL,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (package_id, version),
    UNIQUE (package_id, version_key)
);
CREATE INDEX idx_composer_package_versions_package ON composer_package_versions(package_id);
CREATE INDEX idx_composer_package_versions_registry ON composer_package_versions(registry_id);
CREATE INDEX idx_composer_package_versions_pending ON composer_package_versions(pending_since) WHERE state = 'pending';
