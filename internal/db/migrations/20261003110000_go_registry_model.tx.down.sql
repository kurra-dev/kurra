SET statement_timeout = 0;

DROP TABLE IF EXISTS go_module_versions;
DROP TABLE IF EXISTS go_modules;

CREATE TABLE go_modules (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    escaped_module  text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, escaped_module)
);
CREATE INDEX idx_go_modules_tenant ON go_modules(tenant_id);

CREATE TABLE go_module_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    module_id      uuid NOT NULL REFERENCES go_modules(id) ON DELETE CASCADE,
    version        text NOT NULL,
    go_mod_content text NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (module_id, version)
);
CREATE INDEX idx_go_module_versions_module ON go_module_versions(module_id);
