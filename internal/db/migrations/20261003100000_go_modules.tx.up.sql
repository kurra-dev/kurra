SET statement_timeout = 0;

-- A tenant's own published Go modules: kurra is the origin for these, not a
-- mirror of proxy.golang.org. GOPROXY has no public write API, so modules
-- arrive through an admin upload endpoint. `escaped_module` is the module
-- path in the GOPROXY wire's escaped form (golang.org/x/mod/module.EscapePath:
-- uppercase letters become "!" plus the lowercase letter), the same form the
-- proxy routes use, so a read and a write key off the exact same string.
-- IF NOT EXISTS because a database that predates this migration already has
-- these tables.
CREATE TABLE IF NOT EXISTS go_modules (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    escaped_module  text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, escaped_module)
);
CREATE INDEX IF NOT EXISTS idx_go_modules_tenant ON go_modules(tenant_id);

-- One row per uploaded version. A published version never changes, so
-- nothing here is updated after upload. `go_mod_content` is the go.mod
-- file's raw text, extracted from the uploaded zip so a served .mod response
-- never re-opens the zip.
CREATE TABLE IF NOT EXISTS go_module_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    module_id      uuid NOT NULL REFERENCES go_modules(id) ON DELETE CASCADE,
    version        text NOT NULL,
    go_mod_content text NOT NULL,
    content_digest text NOT NULL, -- sha256 of the .zip; also its blob storage key
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (module_id, version)
);
CREATE INDEX IF NOT EXISTS idx_go_module_versions_module ON go_module_versions(module_id);
