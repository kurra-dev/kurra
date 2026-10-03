SET statement_timeout = 0;

-- Hosted Helm registries are registries of the registry model and hold their
-- charts as OCI artifacts in the hosted OCI engine's tables. The tables of the
-- earlier model, which kept a hostname, a tag index and a chart catalog of
-- their own, are dropped; so are the hostname claims they made.
DELETE FROM registry_hostname_claims
 WHERE hostname IN (SELECT hostname FROM helm_registries);
DROP TABLE IF EXISTS helm_charts;
DROP TABLE IF EXISTS helm_chart_tags;
DROP TABLE IF EXISTS helm_registries;

-- A registry is reached by its slug at /helm/<slug>/ (the classic chart
-- repository) and, when it is an OCI registry, also by hostname. The slug
-- must find one registry whichever way the registry is addressed.
CREATE UNIQUE INDEX registries_helm_slug_idx
    ON registries (tenant_id, slug) WHERE ecosystem = 'helm';

-- A chart name lives in exactly one repository of its registry, fixed by the
-- first push of the name.
CREATE TABLE helm_chart_repos (
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    chart_name  text NOT NULL,
    repo        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (registry_id, chart_name)
);
CREATE INDEX idx_helm_chart_repos_tenant ON helm_chart_repos(tenant_id);

-- One row per accepted push of a chart version: the manifest that carried it,
-- the digests of its chart and provenance layers and the chart's own metadata,
-- which the repository index is built from. version_key is the canonical
-- version, under which versions are compared and tombstoned.
CREATE TABLE helm_chart_versions (
    tenant_id       uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    registry_id     uuid NOT NULL REFERENCES registries(id) ON DELETE CASCADE,
    chart_name      text NOT NULL,
    version         text NOT NULL,
    version_key     text NOT NULL,
    repo            text NOT NULL,
    tag             text NOT NULL,
    manifest_digest text NOT NULL,
    chart_digest    text NOT NULL,
    chart_size      bigint NOT NULL CHECK (chart_size >= 0),
    prov_digest     text NOT NULL DEFAULT '',
    metadata        jsonb NOT NULL DEFAULT '{}'::jsonb,
    pushed_at       timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (registry_id, repo, manifest_digest)
);
CREATE INDEX idx_helm_chart_versions_version ON helm_chart_versions(registry_id, chart_name, version_key);
CREATE INDEX idx_helm_chart_versions_tenant ON helm_chart_versions(tenant_id);
