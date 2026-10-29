SET statement_timeout = 0;

-- A counter per hosted registry that every write changing what its
-- registry-wide documents show (a gem's versions document, Composer's
-- package list) moves forward in its own transaction. A replica keeps a
-- rendered document under the generation it read and rebuilds it once the
-- generation moves. A registry no write has touched has no row: generation 0.
CREATE TABLE IF NOT EXISTS hosted_registry_generations (
    registry_id uuid PRIMARY KEY REFERENCES registries(id) ON DELETE CASCADE,
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    generation  bigint NOT NULL DEFAULT 0,
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_hosted_registry_generations_tenant ON hosted_registry_generations(tenant_id);
