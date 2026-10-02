SET statement_timeout = 0;

-- A tenant's own published Composer packages, scoped to one specific
-- Kind=="published" composer_upstreams row (a tenant can have several
-- Composer upstreams, only some of which are self-hosted rather than
-- mirrors) — see internal/composerpackage and docs/composer/README.md.
--
-- Unlike upstream_credentials.upstream_id (polymorphic across
-- oci_upstreams/apt_upstreams/composer_upstreams/rpm_upstreams, so it
-- can't carry a real FK — see the apt_upstreams migration's comment),
-- this table only ever belongs to composer_upstreams, so it gets a real
-- FK, same as any single-parent child table.
CREATE TABLE IF NOT EXISTS composer_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id uuid NOT NULL REFERENCES composer_upstreams(id) ON DELETE CASCADE,
    -- vendor/name are Composer's own two-segment package-name convention
    -- ("vendor/name") split into columns rather than stored as one
    -- "vendor/name" string, so a lookup never needs to re-parse or
    -- re-escape a slash.
    vendor      text NOT NULL,
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (upstream_id, vendor, name)
);

CREATE INDEX IF NOT EXISTS idx_composer_packages_tenant ON composer_packages(tenant_id);

-- One uploaded version of a composer_packages row. Immutable once
-- published — a re-upload of the same (package, version) is rejected
-- (ErrVersionExists), same posture as Go modules, not npm/Cargo's
-- yankable-but-immutable-content model.
CREATE TABLE IF NOT EXISTS composer_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES composer_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- composer_json is the uploaded package's own composer.json, parsed
    -- at upload time — served back (with kurra's own dist/version/time
    -- fields merged in) directly for the p2/{vendor}/{package}.json
    -- route without re-opening the zip on every read, same "extract once
    -- at upload, serve the extracted form" convention as Go modules'
    -- go_mod_content.
    composer_json  jsonb NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
