CREATE TABLE projects (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    slug       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

ALTER TABLE api_tokens ADD COLUMN project_id uuid REFERENCES projects(id) ON DELETE CASCADE;
ALTER TABLE cached_artifacts ADD COLUMN project_id uuid REFERENCES projects(id) ON DELETE CASCADE;

ALTER TABLE usage_daily_counters ADD COLUMN project_id uuid REFERENCES projects(id) ON DELETE CASCADE;
DROP INDEX idx_usage_daily_counters_key;
CREATE UNIQUE INDEX idx_usage_daily_counters_key
    ON usage_daily_counters (
        tenant_id,
        COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid),
        ecosystem,
        day
    );
