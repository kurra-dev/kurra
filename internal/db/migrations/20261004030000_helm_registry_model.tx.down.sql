SET statement_timeout = 0;

-- Discards the chart metadata of hosted Helm registries. The charts stay in the
-- OCI engine's tables and in storage.
DROP TABLE IF EXISTS helm_chart_versions;
DROP TABLE IF EXISTS helm_chart_repos;
DROP INDEX IF EXISTS registries_helm_slug_idx;

-- The earlier model's tables, as 20261004020000 created them, empty.
CREATE TABLE helm_registries (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name       text NOT NULL,
    hostname   text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE INDEX idx_helm_registries_tenant ON helm_registries(tenant_id);

CREATE TABLE helm_chart_tags (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    registry_id uuid NOT NULL REFERENCES helm_registries(id) ON DELETE CASCADE,
    repository  text NOT NULL,
    tag         text NOT NULL,
    digest      text NOT NULL,
    media_type  text NOT NULL DEFAULT '',
    size_bytes  bigint NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, repository, tag)
);
CREATE INDEX idx_helm_chart_tags_registry_repo ON helm_chart_tags(registry_id, repository);

CREATE TABLE helm_charts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    registry_id    uuid NOT NULL REFERENCES helm_registries(id) ON DELETE CASCADE,
    name           text NOT NULL,
    version        text NOT NULL,
    content_digest text NOT NULL,
    size_bytes     bigint NOT NULL,
    app_version    text NOT NULL DEFAULT '',
    description    text NOT NULL DEFAULT '',
    metadata       jsonb NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (registry_id, name, version)
);
CREATE INDEX idx_helm_charts_registry ON helm_charts(registry_id);
