SET statement_timeout = 0;

DROP TABLE IF EXISTS composer_package_versions;
DROP TABLE IF EXISTS composer_packages;

CREATE TABLE composer_packages (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    upstream_id uuid NOT NULL REFERENCES composer_upstreams(id) ON DELETE CASCADE,
    vendor      text NOT NULL,
    name        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (upstream_id, vendor, name)
);
CREATE INDEX idx_composer_packages_tenant ON composer_packages(tenant_id);

CREATE TABLE composer_package_versions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id     uuid NOT NULL REFERENCES composer_packages(id) ON DELETE CASCADE,
    version        text NOT NULL,
    composer_json  jsonb NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (package_id, version)
);
