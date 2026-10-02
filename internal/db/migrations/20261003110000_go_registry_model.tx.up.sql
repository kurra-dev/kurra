SET statement_timeout = 0;

-- Hosted Go modules belong to a hosted registry, not directly to a tenant.
-- The tables held only disposable data and are replaced.
DROP TABLE IF EXISTS go_module_versions;
DROP TABLE IF EXISTS go_modules;

-- One row per module of a registry. escaped_module is the module path in the
-- GOPROXY wire's escaped form (golang.org/x/mod/module.EscapePath: an
-- uppercase letter becomes "!" and the lowercase letter), the only key
-- lookups use, so module paths that differ in letter case stay distinct.
CREATE TABLE go_modules (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    escaped_module text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, escaped_module)
);
CREATE INDEX idx_go_modules_tenant ON go_modules(tenant_id);

-- One row per uploaded version. A version never changes once ready: the row
-- is the claim on the version while the upload is pending, and its zip lives
-- at a key derived from content_digest
-- (<registry-id>/go/blobs/sha256/<hex>). go_mod_content is the go.mod text
-- (or the one a module without go.mod is served with), so a .mod response
-- never opens the zip.
CREATE TABLE go_module_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id    uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    module_id      uuid NOT NULL REFERENCES go_modules(id) ON DELETE CASCADE,
    version        text NOT NULL,
    -- Canonical form of version (internal/tombstones.CanonicalVersion).
    version_key    text NOT NULL,
    go_mod_content text NOT NULL,
    content_digest text NOT NULL, -- sha256 of the .zip
    size_bytes     bigint NOT NULL,
    published_by   text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'ready' CHECK (state IN ('pending', 'ready', 'removed', 'purged')),
    pending_since  timestamptz,
    removed_at     timestamptz,
    removed_by     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (state <> 'pending' OR pending_since IS NOT NULL),
    UNIQUE (module_id, version),
    UNIQUE (module_id, version_key)
);
CREATE INDEX idx_go_module_versions_module ON go_module_versions(module_id);
CREATE INDEX idx_go_module_versions_registry ON go_module_versions(registry_id);
CREATE INDEX idx_go_module_versions_pending ON go_module_versions(pending_since) WHERE state = 'pending';
